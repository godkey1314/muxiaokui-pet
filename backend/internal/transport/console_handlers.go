package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"muxiaokui-companion/internal/diaglog"
	"muxiaokui-companion/internal/envcheck"
	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/modelmgr"
	"muxiaokui-companion/internal/protocol"
)

type opsHandlers struct {
	logger  *slog.Logger
	env     *envcheck.Detector
	metrics *envcheck.MetricsCollector
	diaglog *diaglog.Service
	models  *modelmgr.Manager
	petSync *PetSyncHub
}

func publishPetSyncEvent(hub *PetSyncHub, eventType, modelID string, display *protocol.Live2DDisplayConfig) {
	if hub == nil {
		return
	}
	var dispCopy *protocol.Live2DDisplayConfig
	if display != nil {
		c := *display
		dispCopy = &c
	}
	hub.Publish(protocol.PetSyncEvent{
		Type:        eventType,
		ModelID:     modelID,
		Display:     dispCopy,
		TimestampMS: time.Now().UnixMilli(),
	})
}

func (h *opsHandlers) handleGetStudioMetrics(w http.ResponseWriter, r *http.Request) {
	if h.metrics == nil {
		writeCodedError(w, h.logger, errcode.MetricsUnavailable, "")
		return
	}
	snap := h.metrics.Collect(r.Context())
	writeJSON(w, h.logger, http.StatusOK, snap)
}

func (h *opsHandlers) handleRecordClientDiagnostics(w http.ResponseWriter, r *http.Request) {
	if h.diaglog == nil {
		writeCodedError(w, h.logger, errcode.DiaglogUnavailable, "")
		return
	}
	var req protocol.ClientDiagnosticEventsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	accepted, err := h.diaglog.RecordClientEvents(req.Events)
	if err != nil {
		if errors.Is(err, diaglog.ErrInvalidInput) {
			writeCodedError(w, h.logger, errcode.InvalidDiagnosticEvents, err.Error())
			return
		}
		h.logger.Warn("record client diagnostics failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		writeCodedError(w, h.logger, errcode.DiaglogWriteFailed, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, protocol.ClientDiagnosticEventsResponse{Accepted: accepted})
}

func (h *opsHandlers) handleGetStudioLogs(w http.ResponseWriter, r *http.Request) {
	if h.diaglog == nil {
		writeCodedError(w, h.logger, errcode.DiaglogUnavailable, "")
		return
	}
	q := r.URL.Query()
	limit := 0
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			writeCodedError(w, h.logger, errcode.InvalidLogQuery, "limit 必须为正整数")
			return
		}
		limit = parsed
	}
	resp, err := h.diaglog.Query(diaglog.QueryOptions{
		Source: q.Get("source"),
		Level:  q.Get("level"),
		Query:  q.Get("q"),
		Limit:  limit,
	})
	if err != nil {
		if errors.Is(err, diaglog.ErrInvalidInput) {
			writeCodedError(w, h.logger, errcode.InvalidLogQuery, err.Error())
			return
		}
		h.logger.Warn("query studio logs failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		writeCodedError(w, h.logger, errcode.DiaglogReadFailed, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *opsHandlers) handleExportStudioLogs(w http.ResponseWriter, r *http.Request) {
	if h.diaglog == nil {
		writeCodedError(w, h.logger, errcode.DiaglogUnavailable, "")
		return
	}
	q := r.URL.Query()
	var metricsPtr *protocol.SystemMetricsSnapshot
	if h.metrics != nil {
		snap := h.metrics.Collect(r.Context())
		metricsPtr = &snap
	}
	var envPtr *protocol.EnvReport
	if h.env != nil && h.models != nil {
		if modelsDir, dirErr := h.models.GetModelsDir(r.Context()); dirErr == nil {
			envCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			if report, detErr := h.env.Detect(envCtx, modelsDir, false); detErr == nil {
				envPtr = &report
			}
			cancel()
		}
	}
	content, err := h.diaglog.ExportText(diaglog.QueryOptions{
		Source: q.Get("source"),
		Level:  q.Get("level"),
		Query:  q.Get("q"),
	}, metricsPtr, envPtr)
	if err != nil {
		if errors.Is(err, diaglog.ErrInvalidInput) {
			writeCodedError(w, h.logger, errcode.InvalidLogQuery, err.Error())
			return
		}
		h.logger.Warn("export studio logs failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		writeCodedError(w, h.logger, errcode.DiaglogExportFailed, "")
		return
	}
	filename := fmt.Sprintf("muxiaokui-diagnostics-%s.txt", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, content)
}

func (h *opsHandlers) handlePetEventsSSE(w http.ResponseWriter, r *http.Request) {
	if h.petSync == nil {
		writeCodedError(w, h.logger, errcode.PetSyncUnavailable, "")
		return
	}
	ch, unsub := h.petSync.Subscribe()
	if ch == nil {
		writeCodedError(w, h.logger, errcode.PetSyncBusy, "")
		return
	}
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	_ = rc.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			_ = rc.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			raw, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func (h *opsHandlers) handleGetEnv(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	modelsDir, err := h.models.GetModelsDir(r.Context())
	if err != nil {
		h.logger.Error("failed to resolve models dir for env", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.EnvModelsDirFailed, "")
		return
	}
	forceRefresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	report, err := h.env.Detect(r.Context(), modelsDir, forceRefresh)
	if err != nil {
		h.logger.Error("env detection failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.EnvDetectFailed, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, report)
}

func serveStaticMediaFile(w http.ResponseWriter, r *http.Request, logger *slog.Logger, filePath, mimeType, cacheControl string, code errcode.Code, label string) {
	f, err := os.Open(filePath)
	if err != nil {
		writeCodedError(w, logger, code, "无法读取"+label+"文件")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeCodedError(w, logger, code, label+"文件无效")
		return
	}
	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(filePath), info.ModTime(), f)
}

func writeDecodeError(w http.ResponseWriter, logger *slog.Logger, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeCodedError(w, logger, errcode.RequestTooLarge, "")
		return
	}
	writeCodedError(w, logger, errcode.InvalidJSON, err.Error())
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSONBodyWithLimit(w, r, dst, maxJSONBytes)
}

func decodeJSONBodyWithLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}
