package modelmgr

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
	"muxiaokui-companion/internal/sysproxy"
	"muxiaokui-companion/internal/voiceplan"
)

func disabledSystemProxy() sysproxy.Config {
	return sysproxy.Config{}
}

func newTestManager(t *testing.T, modelCat, rtCat []CatalogItem) (*Manager, string) {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        filepath.Join(root, ".runtime"),
		DefaultModelsDir:  filepath.Join(root, "models"),
		ModelCatalog:      modelCat,
		RuntimeCatalog:    rtCat,
		SystemProxyLookup: disabledSystemProxy,
	}, st, logger)
	t.Cleanup(mgr.Shutdown)
	return mgr, root
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func waitDownloadDone(t *testing.T, mgr *Manager, kind ItemKind, id string) protocol.DownloadProgress {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p := mgr.snapshotProgress(kind, id)
		if !p.Active {
			return p
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for download %s/%s", kind, id)
	return protocol.DownloadProgress{}
}

func TestDefaultCatalogsPinAllSHA256Checksums(t *testing.T) {
	models := DefaultModelCatalog()
	for _, m := range models {
		if len(m.MirrorURLs) == 0 || !strings.Contains(m.MirrorURLs[0], "modelscope.cn") {
			t.Fatalf("model %s must prioritize direct ModelScope CDN as first mirror, got %v", m.ID, m.MirrorURLs)
		}
	}
	runtimes := DefaultRuntimeCatalog()
	for _, rt := range runtimes {
		if len(rt.MirrorURLs) == 0 {
			t.Fatalf("runtime %s must configure at least one domestic MirrorURL for proxy-free China installs", rt.ID)
		}
		firstMirror, err := url.Parse(rt.MirrorURLs[0])
		if err != nil || !sysproxy.IsDirectDomesticCDNHost(firstMirror.Hostname()) {
			t.Fatalf("runtime %s first mirror %q must resolve to a direct domestic CDN host", rt.ID, rt.MirrorURLs[0])
		}
		if rt.ID == protocol.RuntimeIDLlama {
			host := strings.ToLower(firstMirror.Hostname())
			if host != "modelscope.cn" && !strings.HasSuffix(host, ".modelscope.cn") {
				t.Fatalf("runtime %s must prioritize ModelScope direct CDN as first mirror, got host=%q (%v)", rt.ID, host, rt.MirrorURLs)
			}
		}
	}
	all := append(models, runtimes...)
	for _, item := range all {
		if !item.RequireChecksum || len(item.SHA256) != 64 {
			t.Fatalf("catalog item %s missing pinned 64-char sha256 or RequireChecksum", item.ID)
		}
		if _, err := hex.DecodeString(item.SHA256); err != nil {
			t.Fatalf("catalog item %s has invalid hex sha256: %v", item.ID, err)
		}
		if strings.Contains(item.DownloadURL, "gh-proxy") {
			t.Fatalf("catalog item %s must not reference deprecated gh-proxy in DownloadURL", item.ID)
		}
		for _, mURL := range item.MirrorURLs {
			if strings.Contains(mURL, "gh-proxy") {
				t.Fatalf("catalog item %s must not reference deprecated gh-proxy in MirrorURLs: %q", item.ID, mURL)
			}
		}
		for _, comp := range item.CompanionFiles {
			if len(comp.SHA256) != 64 {
				t.Fatalf("catalog item %s companion %s missing pinned 64-char sha256", item.ID, comp.RelPath)
			}
			if _, err := hex.DecodeString(comp.SHA256); err != nil {
				t.Fatalf("catalog item %s companion %s has invalid hex sha256: %v", item.ID, comp.RelPath, err)
			}
			if len(comp.MirrorURLs) == 0 || !strings.Contains(comp.MirrorURLs[0], "modelscope.cn") {
				t.Fatalf("catalog item %s companion %s must prioritize ModelScope CDN, got %v", item.ID, comp.RelPath, comp.MirrorURLs)
			}
		}
	}
}

func TestDownloadResumeChecksumAndContentRangeValidation(t *testing.T) {
	ctx := context.Background()
	payload := bytes.Repeat([]byte("muxiaokui-model-chunk-"), 4096)
	validHash := sha256Hex(payload)
	var rangeHeaderSeen atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad-range" {
			w.Header().Set("Content-Range", "bytes 0-10/100")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("01234567890"))
			return
		}
		if strings.HasPrefix(r.Header.Get("Range"), "bytes=") {
			rangeHeaderSeen.Store(true)
		}
		http.ServeContent(w, r, "weights.bin", time.Now(), bytes.NewReader(payload))
	}))
	defer srv.Close()

	mgr, root := newTestManager(t, []CatalogItem{
		{
			ID:              "test-stt",
			Kind:            KindModel,
			Slot:            "stt",
			Name:            "Test STT",
			Version:         "v1",
			DownloadURL:     srv.URL + "/weights.bin",
			SHA256:          validHash,
			RequireChecksum: true,
			RelPath:         "stt/weights.bin",
		},
		{
			ID:              "bad-hash-model",
			Kind:            KindModel,
			Slot:            "tts",
			Name:            "Corrupted Model",
			Version:         "v1",
			DownloadURL:     srv.URL + "/weights.bin",
			SHA256:          strings.Repeat("0", 64),
			RequireChecksum: true,
			RelPath:         "tts/bad.bin",
		},
		{
			ID:              "bad-range-model",
			Kind:            KindModel,
			Slot:            "llm",
			Name:            "Bad Range",
			Version:         "v1",
			DownloadURL:     srv.URL + "/bad-range",
			SHA256:          validHash,
			RequireChecksum: true,
			RelPath:         "llm/bad-range.bin",
		},
	}, nil)

	// Pre-write first half into .part to verify Range resume path.
	partPath := filepath.Join(root, "models", "stt", "weights.bin.part")
	if err := os.MkdirAll(filepath.Dir(partPath), 0o755); err != nil {
		t.Fatalf("mkdir part dir: %v", err)
	}
	if err := os.WriteFile(partPath, payload[:len(payload)/2], 0o644); err != nil {
		t.Fatalf("write part: %v", err)
	}

	if err := mgr.StartDownload(ctx, KindModel, "test-stt", false); err != nil {
		t.Fatalf("start download: %v", err)
	}
	prog := waitDownloadDone(t, mgr, KindModel, "test-stt")
	if prog.Error != "" || prog.Percent != 100 {
		t.Fatalf("expected clean 100%% completion, got %+v", prog)
	}
	if !rangeHeaderSeen.Load() {
		t.Fatalf("expected HTTP Range header for .part resume")
	}

	gotBytes, err := os.ReadFile(filepath.Join(root, "models", "stt", "weights.bin"))
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded file content mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// Verify bad Content-Range offset is rejected instead of corrupting file.
	badRangePart := filepath.Join(root, "models", "llm", "bad-range.bin.part")
	if err := os.MkdirAll(filepath.Dir(badRangePart), 0o755); err != nil {
		t.Fatalf("mkdir bad range dir: %v", err)
	}
	if err := os.WriteFile(badRangePart, []byte("existing-prefix"), 0o644); err != nil {
		t.Fatalf("write bad range part: %v", err)
	}
	if err := mgr.StartDownload(ctx, KindModel, "bad-range-model", false); err != nil {
		t.Fatalf("start bad range download: %v", err)
	}
	brProg := waitDownloadDone(t, mgr, KindModel, "bad-range-model")
	if !strings.Contains(brProg.Error, ErrRangeMismatch.Error()) {
		t.Fatalf("expected range mismatch error, got %+v", brProg)
	}

	// Verify bad checksum cleans up .part and marks corrupted.
	if err := mgr.StartDownload(ctx, KindModel, "bad-hash-model", false); err != nil {
		t.Fatalf("start bad hash download: %v", err)
	}
	badProg := waitDownloadDone(t, mgr, KindModel, "bad-hash-model")
	if badProg.Error == "" {
		t.Fatalf("expected checksum mismatch error")
	}
	if _, err := os.Stat(filepath.Join(root, "models", "tts", "bad.bin.part")); !os.IsNotExist(err) {
		t.Fatalf("expected corrupted .part to be removed")
	}
	modelsResp, err := mgr.ListModels(ctx)
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	if modelsResp.Items[0].Status != "ready" || modelsResp.Items[1].Status != "corrupted" {
		t.Fatalf("unexpected model statuses: %+v", modelsResp.Items)
	}

	// Delete ready model and verify removal.
	if err := mgr.DeleteModel(ctx, "test-stt"); err != nil {
		t.Fatalf("delete model: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "models", "stt", "weights.bin")); !os.IsNotExist(err) {
		t.Fatalf("expected deleted model file gone")
	}
}

func TestDeleteWaitsForActiveDownloadAndNamespacesAreIsolated(t *testing.T) {
	ctx := context.Background()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial-stream"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()

	mgr, root := newTestManager(t, []CatalogItem{
		{
			ID:          "shared-id",
			Kind:        KindModel,
			Slot:        "stt",
			Name:        "Slow Model",
			Version:     "v1",
			DownloadURL: srv.URL + "/slow-model",
			RelPath:     "stt/slow.bin",
		},
	}, []CatalogItem{
		{
			ID:          "shared-id",
			Kind:        KindRuntime,
			Name:        "Slow Runtime",
			Version:     "v1",
			DownloadURL: srv.URL + "/slow-rt",
			RelPath:     "_downloads/slow.zip",
		},
	})

	if err := mgr.StartDownload(ctx, KindModel, "shared-id", false); err != nil {
		t.Fatalf("start slow model: %v", err)
	}
	<-started

	// Switching modelsDir while a model download is active must be rejected.
	if _, err := mgr.SetModelsDir(ctx, t.TempDir()); !errors.Is(err, ErrDownloadsInFlight) {
		t.Fatalf("expected ErrDownloadsInFlight, got %v", err)
	}

	// Dedup check.
	if err := mgr.StartDownload(ctx, KindModel, "shared-id", false); !errors.Is(err, ErrAlreadyDownloading) {
		t.Fatalf("expected ErrAlreadyDownloading, got %v", err)
	}

	// Start runtime download with same ID — must NOT collide with KindModel namespace.
	if err := mgr.StartDownload(ctx, KindRuntime, "shared-id", false); err != nil {
		t.Fatalf("expected isolated KindRuntime namespace, got %v", err)
	}
	<-started

	// Deleting active model must wait for handle close & cleanly remove .part without affecting KindRuntime.
	if err := mgr.DeleteModel(ctx, "shared-id"); err != nil {
		t.Fatalf("delete active model failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "models", "stt", "slow.bin.part")); !os.IsNotExist(err) {
		t.Fatalf("expected .part removed cleanly after waiting for download exit")
	}
	if !mgr.snapshotProgress(KindRuntime, "shared-id").Active {
		t.Fatalf("expected KindRuntime download to remain active after deleting KindModel")
	}

	// Cancel KindModel must not cancel KindRuntime.
	if mgr.CancelDownload(KindModel, "shared-id") {
		t.Fatalf("expected KindModel cancel false")
	}
	if !mgr.CancelDownload(KindRuntime, "shared-id") {
		t.Fatalf("expected KindRuntime cancel true")
	}
	rtProg := waitDownloadDone(t, mgr, KindRuntime, "shared-id")
	if rtProg.Error != "" {
		t.Fatalf("expected cancelled download to clear error message, got %q", rtProg.Error)
	}

	// Shutdown blocks new downloads cleanly.
	mgr.Shutdown()
	if err := mgr.StartDownload(ctx, KindModel, "shared-id", false); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("expected ErrShuttingDown after Shutdown, got %v", err)
	}
}

func TestTruncatedStreamPreservesPartAnd416FinalizesCompletePart(t *testing.T) {
	ctx := context.Background()
	payload := bytes.Repeat([]byte("chunk-data-"), 512)
	validHash := sha256Hex(payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/truncated":
			// Advertise full Content-Length, flush 1024 bytes, then drop TCP abruptly.
			w.Header().Set("Content-Length", "5632")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:1024])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, buf, err := hj.Hijack(); err == nil {
					_ = buf.Flush()
					_ = conn.Close()
				}
			}
		case "/full":
			http.ServeContent(w, r, "full.bin", time.Now(), bytes.NewReader(payload))
		}
	}))
	defer srv.Close()

	mgr, root := newTestManager(t, []CatalogItem{
		{
			ID:              "trunc-model",
			Kind:            KindModel,
			Slot:            "stt",
			Name:            "Truncated",
			Version:         "v1",
			DownloadURL:     srv.URL + "/truncated",
			SHA256:          validHash,
			RequireChecksum: true,
			RelPath:         "stt/trunc.bin",
		},
		{
			ID:              "already-complete-416",
			Kind:            KindModel,
			Slot:            "tts",
			Name:            "Complete416",
			Version:         "v1",
			DownloadURL:     srv.URL + "/full",
			SHA256:          validHash,
			RequireChecksum: true,
			RelPath:         "tts/full.bin",
		},
	}, nil)

	// Early EOF must preserve .part (not delete it as corrupted).
	if err := mgr.StartDownload(ctx, KindModel, "trunc-model", false); err != nil {
		t.Fatalf("start truncated download: %v", err)
	}
	prog := waitDownloadDone(t, mgr, KindModel, "trunc-model")
	if prog.Error == "" {
		t.Fatalf("expected error on truncated stream")
	}
	partInfo, statErr := os.Stat(filepath.Join(root, "models", "stt", "trunc.bin.part"))
	if statErr != nil || partInfo.Size() == 0 {
		t.Fatalf("expected .part file preserved after truncated stream, err=%v", statErr)
	}

	// Pre-write complete valid file into .part -> server returns 416 -> must verify SHA256 and finalize directly.
	completePart := filepath.Join(root, "models", "tts", "full.bin.part")
	if err := os.MkdirAll(filepath.Dir(completePart), 0o755); err != nil {
		t.Fatalf("mkdir completePart: %v", err)
	}
	if err := os.WriteFile(completePart, payload, 0o644); err != nil {
		t.Fatalf("write completePart: %v", err)
	}
	if err := mgr.StartDownload(ctx, KindModel, "already-complete-416", false); err != nil {
		t.Fatalf("start 416 resume: %v", err)
	}
	prog416 := waitDownloadDone(t, mgr, KindModel, "already-complete-416")
	if prog416.Error != "" || prog416.Percent != 100 {
		t.Fatalf("expected 416 complete .part to finalize cleanly, got %+v", prog416)
	}
	if _, err := os.Stat(filepath.Join(root, "models", "tts", "full.bin")); err != nil {
		t.Fatalf("expected finalized file after 416 recovery: %v", err)
	}

	// Non-loopback plain http URL must be rejected.
	if err := validateDownloadURL("http://example.com/weights.bin"); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("expected ErrInvalidURL for non-loopback plain http, got %v", err)
	}
}

func TestRuntimeZipExtractionPrefixFilterAndZipSlipDefense(t *testing.T) {
	ctx := context.Background()

	var goodZip bytes.Buffer
	zw := zip.NewWriter(&goodZip)
	f1, err := zw.Create("ffmpeg-9.1-essentials/bin/ffmpeg.exe")
	if err != nil {
		t.Fatalf("create zip entry 1: %v", err)
	}
	if _, err := f1.Write([]byte("portable-ffmpeg")); err != nil {
		t.Fatalf("write zip entry 1: %v", err)
	}
	f2, err := zw.Create("ffmpeg-9.1-essentials/doc/readme.txt")
	if err != nil {
		t.Fatalf("create zip entry 2: %v", err)
	}
	if _, err := f2.Write([]byte("should-be-filtered-out")); err != nil {
		t.Fatalf("write zip entry 2: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	zipHash := sha256Hex(goodZip.Bytes())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "ffmpeg.zip", time.Now(), bytes.NewReader(goodZip.Bytes()))
	}))
	defer srv.Close()

	mgr, root := newTestManager(t, nil, []CatalogItem{
		{
			ID:                protocol.RuntimeIDFFmpeg,
			Kind:              KindRuntime,
			Name:              "FFmpeg",
			Version:           "9.1",
			DownloadURL:       srv.URL + "/ffmpeg.zip",
			SHA256:            zipHash,
			RequireChecksum:   true,
			RelPath:           "_downloads/ffmpeg.zip",
			ExtractSubdir:     "bin",
			StripTopFolder:    true,
			ExtractOnlyPrefix: "bin/",
			VerifyRelBin:      "bin/ffmpeg.exe",
		},
	})

	if err := mgr.StartDownload(ctx, KindRuntime, protocol.RuntimeIDFFmpeg, false); err != nil {
		t.Fatalf("start runtime install: %v", err)
	}
	prog := waitDownloadDone(t, mgr, KindRuntime, protocol.RuntimeIDFFmpeg)
	if prog.Error != "" {
		t.Fatalf("runtime install failed: %s", prog.Error)
	}
	rtList := mgr.ListRuntimeItems()
	if len(rtList.Items) != 1 || rtList.Items[0].Status != "ready" {
		t.Fatalf("expected runtime-ffmpeg ready, got %+v", rtList.Items)
	}
	if _, err := os.Stat(filepath.Join(root, ".runtime", "bin", "readme.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected non-bin doc entry filtered out")
	}

	// Verify zip-slip attack is rejected and atomic staging leaves target dir uncreated.
	evilZipPath := filepath.Join(root, "evil.zip")
	ef, err := os.Create(evilZipPath)
	if err != nil {
		t.Fatalf("create evil zip: %v", err)
	}
	ezw := zip.NewWriter(ef)
	entry, err := ezw.Create("../../escape.txt")
	if err != nil {
		t.Fatalf("create evil entry: %v", err)
	}
	if _, err := entry.Write([]byte("pwned")); err != nil {
		t.Fatalf("write evil entry: %v", err)
	}
	if err := ezw.Close(); err != nil {
		t.Fatalf("close evil zip: %v", err)
	}
	if err := ef.Close(); err != nil {
		t.Fatalf("close evil file: %v", err)
	}

	safeTarget := filepath.Join(root, "safe")
	if err := extractZipSafe(ctx, evilZipPath, safeTarget, false, "", ""); err == nil {
		t.Fatalf("expected zip-slip entry to be rejected")
	}
	if _, err := os.Stat(safeTarget); !os.IsNotExist(err) {
		t.Fatalf("expected failed atomic extraction to leave target uncreated")
	}

	// Verify permission whitelist strips group/world write bits.
	if got := normalizedExtractPerm("lib.txt", 0o666); got != 0o644 {
		t.Fatalf("expected 0644 stripped perm, got %o", got)
	}
	if got := normalizedExtractPerm("tool.exe", 0o777); got != 0o755 {
		t.Fatalf("expected 0755 stripped perm, got %o", got)
	}
}

func TestSetModelsDirChecksDiskSpaceAndConcurrencyCap(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	lowSpace := 0.2
	mgr := NewManager(Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		DiskFreeGB:       func(string) *float64 { return &lowSpace },
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if _, err := mgr.SetModelsDir(ctx, t.TempDir()); !errors.Is(err, ErrInvalidModelsDir) {
		t.Fatalf("expected ErrInvalidModelsDir when disk free < min threshold, got %v", err)
	}

	// Verify maxConcurrentDownloads cap rejects the 3rd simultaneous download.
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	defer close(release)
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("slow"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer slowSrv.Close()

	mgrCap, _ := newTestManager(t, []CatalogItem{
		{ID: "m1", Kind: KindModel, Slot: "stt", Name: "M1", Version: "v1", DownloadURL: slowSrv.URL + "/1", RelPath: "stt/1.bin"},
		{ID: "m2", Kind: KindModel, Slot: "tts", Name: "M2", Version: "v1", DownloadURL: slowSrv.URL + "/2", RelPath: "tts/2.bin"},
		{ID: "m3", Kind: KindModel, Slot: "llm", Name: "M3", Version: "v1", DownloadURL: slowSrv.URL + "/3", RelPath: "llm/3.bin"},
	}, nil)

	if err := mgrCap.StartDownload(ctx, KindModel, "m1", false); err != nil {
		t.Fatalf("start m1: %v", err)
	}
	<-started
	if err := mgrCap.StartDownload(ctx, KindModel, "m2", false); err != nil {
		t.Fatalf("start m2: %v", err)
	}
	<-started
	if err := mgrCap.StartDownload(ctx, KindModel, "m3", false); !errors.Is(err, ErrTooManyDownloads) {
		t.Fatalf("expected ErrTooManyDownloads on 3rd concurrent download, got %v", err)
	}
	mgrCap.CancelDownload(KindModel, "m1")
	mgrCap.CancelDownload(KindModel, "m2")
	waitDownloadDone(t, mgrCap, KindModel, "m1")
	waitDownloadDone(t, mgrCap, KindModel, "m2")
}

func TestModelsDirSwitchRescansAndIsolatesCorruptedState(t *testing.T) {
	ctx := context.Background()
	mgr, _ := newTestManager(t, []CatalogItem{
		{
			ID:      "sensevoice-small-int8",
			Kind:    KindModel,
			Slot:    "stt",
			Name:    "SenseVoice",
			Version: "v1",
			RelPath: "stt/sensevoice.bin",
		},
	}, nil)

	customDir := t.TempDir()
	preFile := filepath.Join(customDir, "stt", "sensevoice.bin")
	if err := os.MkdirAll(filepath.Dir(preFile), 0o755); err != nil {
		t.Fatalf("mkdir custom model: %v", err)
	}
	if err := os.WriteFile(preFile, []byte("existing-weight"), 0o644); err != nil {
		t.Fatalf("write pre-existing weight: %v", err)
	}

	updatedDir, err := mgr.SetModelsDir(ctx, customDir)
	if err != nil || updatedDir != filepath.Clean(customDir) {
		t.Fatalf("set models dir failed: dir=%q err=%v", updatedDir, err)
	}
	listResp, err := mgr.ListModels(ctx)
	if err != nil || listResp.Items[0].Status != "ready" {
		t.Fatalf("expected pre-existing model auto-scanned as ready, got %+v err=%v", listResp.Items, err)
	}

	// Switching to a fresh empty directory must report not_installed (not carry over old dir state).
	emptyDir := t.TempDir()
	if _, err := mgr.SetModelsDir(ctx, emptyDir); err != nil {
		t.Fatalf("switch to empty dir: %v", err)
	}
	listResp2, err := mgr.ListModels(ctx)
	if err != nil || listResp2.Items[0].Status != "not_installed" {
		t.Fatalf("expected not_installed in fresh empty dir, got %+v err=%v", listResp2.Items, err)
	}

	if _, err := mgr.SetModelsDir(ctx, "   "); !errors.Is(err, ErrInvalidModelsDir) {
		t.Fatalf("expected ErrInvalidModelsDir on empty path, got %v", err)
	}
}

type recordedBootstrapCmd struct {
	dir  string
	name string
	args []string
	env  []string
}

type stubBootstrapRunner struct {
	mu    sync.Mutex
	calls []recordedBootstrapCmd
	fn    func(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error)
}

func (s *stubBootstrapRunner) RunWithEnv(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error) {
	s.mu.Lock()
	s.calls = append(s.calls, recordedBootstrapCmd{
		dir:  dir,
		name: name,
		args: append([]string(nil), args...),
		env:  append([]string(nil), env...),
	})
	s.mu.Unlock()
	return s.fn(ctx, env, dir, name, args...)
}

func (s *stubBootstrapRunner) snapshotCalls() []recordedBootstrapCmd {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedBootstrapCmd(nil), s.calls...)
}

func makeTestZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func waitBootstrapDone(t *testing.T, mgr *Manager) protocol.RuntimeBootstrapStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.BootstrapStatus()
		if !st.Active {
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for runtime bootstrap")
	return protocol.RuntimeBootstrapStatus{}
}

func TestRuntimeBootstrapInstallsAllSixIsolatedAndSkipsReady(t *testing.T) {
	hostSentinel := filepath.Join(t.TempDir(), "host-poison-bin")
	t.Setenv("PATH", hostSentinel+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PYTHONPATH", filepath.Join(hostSentinel, "site-packages"))
	t.Setenv("NODE_PATH", filepath.Join(hostSentinel, "node_modules"))
	t.Setenv("APPDATA", filepath.Join(hostSentinel, "host-appdata"))
	t.Setenv("LOCALAPPDATA", filepath.Join(hostSentinel, "host-localappdata"))

	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	nodeZip := makeTestZipBytes(t, map[string]string{
		"node-v22/node.exe":                        "node-bin",
		"node-v22/node_modules/npm/bin/npm-cli.js": "npm-cli",
	})
	uvZip := makeTestZipBytes(t, map[string]string{
		"uv.exe": "uv-bin",
	})
	ffmpegZip := makeTestZipBytes(t, map[string]string{
		"ffmpeg-9.1/bin/ffmpeg.exe": "ffmpeg-bin",
	})
	llamaZip := makeTestZipBytes(t, map[string]string{
		"llama-server.exe": "llama-bin",
	})
	smartTurnOnnx := []byte("smart-turn-v3.2-cpu-onnx-test-payload")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node.zip":
			http.ServeContent(w, r, "node.zip", time.Now(), bytes.NewReader(nodeZip))
		case "/uv.zip":
			http.ServeContent(w, r, "uv.zip", time.Now(), bytes.NewReader(uvZip))
		case "/ffmpeg.zip":
			http.ServeContent(w, r, "ffmpeg.zip", time.Now(), bytes.NewReader(ffmpegZip))
		case "/llama.zip":
			http.ServeContent(w, r, "llama.zip", time.Now(), bytes.NewReader(llamaZip))
		case "/smart-turn.onnx":
			http.ServeContent(w, r, "smart-turn.onnx", time.Now(), bytes.NewReader(smartTurnOnnx))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var failDSHProbe atomic.Bool
	var installCalls atomic.Int32
	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, _ []string, _ string, name string, args ...string) ([]byte, error) {
			// Handle health probes before skip.
			if len(args) == 1 && (args[0] == "-v" || args[0] == "--version" || args[0] == "-version") {
				if failDSHProbe.Load() && strings.Contains(strings.ToLower(name), "dsh") {
					return []byte("corrupted dsh binary"), errors.New("exit status 1")
				}
				if args[0] == "-v" {
					return []byte("v24.24.0"), nil
				}
				return []byte("v1.0.0"), nil
			}
			if strings.HasSuffix(name, "node.exe") {
				installCalls.Add(1)
				dshBin := filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh.cmd")
				if err := os.MkdirAll(filepath.Dir(dshBin), 0o755); err != nil {
					return nil, err
				}
				return []byte("installed dsh"), os.WriteFile(dshBin, []byte("dsh"), 0o755)
			}
			if strings.HasSuffix(name, "uv.exe") && len(args) >= 2 && args[0] == "python" && args[1] == "install" {
				installCalls.Add(1)
				pyBin := filepath.Join(rtDir, "python", "cpython-3.12", "python.exe")
				if err := os.MkdirAll(filepath.Dir(pyBin), 0o755); err != nil {
					return nil, err
				}
				return []byte("installed python"), os.WriteFile(pyBin, []byte("py"), 0o755)
			}
			return nil, errors.New("unexpected command")
		},
	}

	mgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        rtDir,
		DSHHome:           dshHome,
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		RuntimeCatalog: []CatalogItem{
			{
				ID:              protocol.RuntimeIDNode,
				Kind:            KindRuntime,
				Name:            "Node",
				Version:         "v22.18.0",
				DownloadURL:     srv.URL + "/node.zip",
				SHA256:          sha256Hex(nodeZip),
				RequireChecksum: true,
				RelPath:         "_downloads/node.zip",
				ExtractSubdir:   "node",
				StripTopFolder:  true,
				VerifyRelBin:    "node/node.exe",
			},
			{
				ID:              protocol.RuntimeIDUV,
				Kind:            KindRuntime,
				Name:            "uv",
				Version:         "0.13.16",
				DownloadURL:     srv.URL + "/uv.zip",
				SHA256:          sha256Hex(uvZip),
				RequireChecksum: true,
				RelPath:         "_downloads/uv.zip",
				ExtractSubdir:   "uv",
				StripTopFolder:  false,
				VerifyRelBin:    "uv/uv.exe",
			},
			{
				ID:                protocol.RuntimeIDFFmpeg,
				Kind:              KindRuntime,
				Name:              "FFmpeg",
				Version:           "9.1",
				DownloadURL:       srv.URL + "/ffmpeg.zip",
				SHA256:            sha256Hex(ffmpegZip),
				RequireChecksum:   true,
				RelPath:           "_downloads/ffmpeg.zip",
				ExtractSubdir:     "bin",
				StripTopFolder:    true,
				ExtractOnlyPrefix: "bin/",
				VerifyRelBin:      "bin/ffmpeg.exe",
			},
			{
				ID:              protocol.RuntimeIDLlama,
				Kind:            KindRuntime,
				Name:            "llama.cpp",
				Version:         "b13385",
				DownloadURL:     srv.URL + "/llama.zip",
				SHA256:          sha256Hex(llamaZip),
				RequireChecksum: true,
				RelPath:         "_downloads/llama.zip",
				ExtractSubdir:   "llama",
				StripTopFolder:  false,
				VerifyRelBin:    "llama/llama-server.exe",
			},
			{
				ID:              protocol.RuntimeIDSmartTurn,
				Kind:            KindRuntime,
				Name:            "Smart Turn v3.2",
				Version:         "v3.2-cpu",
				DownloadURL:     srv.URL + "/smart-turn.onnx",
				SHA256:          sha256Hex(smartTurnOnnx),
				RequireChecksum: true,
				RelPath:         protocol.SmartTurnModelRelPath,
				VerifyRelBin:    protocol.SmartTurnModelRelPath,
			},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("start runtime bootstrap: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled || len(res.Steps) != 9 {
		t.Fatalf("expected clean 9-step bootstrap, got %+v", res)
	}
	for _, step := range res.Steps {
		if step.ID == protocol.RuntimeIDVoiceSttEnv || step.ID == protocol.RuntimeIDVoiceTtsEnv {
			if step.Status != "skipped" || step.Percent != 100 {
				t.Fatalf("expected %s skipped@100%% when sidecars/voice is absent, got %+v", step.ID, step)
			}
			continue
		}
		if step.Status != "done" || step.Percent != 100 {
			t.Fatalf("expected step %s done@100%%, got %+v", step.ID, step)
		}
	}

	// Verify exact npm (DSH) and uv (Python 3.12) args + strict host PATH/env stripping.
	// Parallel branches may invoke DSH and Python in any order, so match calls by binary name.
	calls := runner.snapshotCalls()
	if len(calls) != 2 {
		t.Fatalf("expected 2 isolated subprocess calls (dsh + python), got %d", len(calls))
	}
	var dshCall, pyCall *recordedBootstrapCmd
	for i := range calls {
		if strings.HasSuffix(calls[i].name, "node.exe") {
			dshCall = &calls[i]
		} else if strings.HasSuffix(calls[i].name, "uv.exe") {
			pyCall = &calls[i]
		}
	}
	if dshCall == nil || pyCall == nil {
		t.Fatalf("expected both node.exe (dsh) and uv.exe (python) calls, got %+v", calls)
	}
	wantDSHArgs := []string{
		filepath.Join(rtDir, "node", "node_modules", "npm", "bin", "npm-cli.js"),
		"install",
		"--prefix", filepath.Join(rtDir, "dsh"),
		"--no-audit",
		"--no-fund",
		"--prefer-offline",
		"--progress=false",
		"--loglevel=error",
		pinnedDSHPackage,
	}
	if !reflect.DeepEqual(dshCall.args, wantDSHArgs) {
		t.Fatalf("unexpected npm args:\n got: %v\nwant: %v", dshCall.args, wantDSHArgs)
	}
	wantPyArgs := []string{
		"python",
		"install",
		pinnedPythonVersion,
		"--install-dir", filepath.Join(rtDir, "python"),
	}
	if !reflect.DeepEqual(pyCall.args, wantPyArgs) {
		t.Fatalf("unexpected uv args:\n got: %v\nwant: %v", pyCall.args, wantPyArgs)
	}
	for _, c := range calls {
		envMap := map[string]string{}
		for _, kv := range c.env {
			if k, v, ok := strings.Cut(kv, "="); ok {
				envMap[k] = v
			}
		}
		if strings.Contains(envMap["PATH"], hostSentinel) {
			t.Fatalf("host PATH leaked into isolated env: %q", envMap["PATH"])
		}
		if _, leaked := envMap["PYTHONPATH"]; leaked {
			t.Fatalf("host PYTHONPATH leaked into isolated env")
		}
		if _, leaked := envMap["NODE_PATH"]; leaked {
			t.Fatalf("host NODE_PATH leaked into isolated env")
		}
		if envMap["DSH_HOME"] != dshHome ||
			envMap["HOME"] != dshHome ||
			envMap["PYTHONNOUSERSITE"] != "1" ||
			envMap["UV_PYTHON_INSTALL_DIR"] != filepath.Join(rtDir, "python") ||
			envMap["UV_CACHE_DIR"] != filepath.Join(rtDir, "uv-cache") ||
			envMap["npm_config_cache"] != filepath.Join(rtDir, "npm-cache") ||
			envMap["npm_config_prefix"] != filepath.Join(rtDir, "dsh") {
			t.Fatalf("isolated bootstrap env missing required isolation vars: %+v", envMap)
		}
		if !strings.Contains(envMap["PATH"], filepath.Join(rtDir, "node")) {
			t.Fatalf("isolated bootstrap PATH missing runtime/node: %q", envMap["PATH"])
		}
		if runtime.GOOS == "windows" {
			if envMap["APPDATA"] != filepath.Join(rtDir, "appdata") || envMap["LOCALAPPDATA"] != filepath.Join(rtDir, "localappdata") {
				t.Fatalf("isolated bootstrap APPDATA/LOCALAPPDATA not isolated: APPDATA=%q LOCALAPPDATA=%q", envMap["APPDATA"], envMap["LOCALAPPDATA"])
			}
		}
	}

	// Re-running bootstrap when all 5 pass version probes must skip all 5 without install subprocesses.
	prevInstalls := installCalls.Load()
	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("second bootstrap: %v", err)
	}
	res2 := waitBootstrapDone(t, mgr)
	for _, step := range res2.Steps {
		if step.Status != "skipped" {
			t.Fatalf("expected step %s skipped on second run, got %+v", step.ID, step)
		}
	}
	if installCalls.Load() != prevInstalls {
		t.Fatalf("expected zero install invocations when all runtimes pass probe")
	}

	// Corrupting DSH probe must force repair reinstall instead of skipping a broken binary.
	failDSHProbe.Store(true)
	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("third bootstrap (repair corrupted dsh): %v", err)
	}
	res3 := waitBootstrapDone(t, mgr)
	if res3.Error != "" || res3.Steps[1].ID != protocol.RuntimeIDDSH || res3.Steps[1].Status != "done" {
		t.Fatalf("expected corrupted DSH step to reinstall cleanly, got %+v", res3)
	}
	if installCalls.Load() != prevInstalls+1 {
		t.Fatalf("expected exactly 1 repair install call for corrupted DSH, got %d", installCalls.Load()-prevInstalls)
	}
}

func TestRuntimeBootstrapUpgradesOldNodeAndRunsAfterDSHCallback(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Pre-place old Node + DSH + uv + Python + FFmpeg so only Node upgrade & DSH profile callback run.
	for _, rel := range []string{
		"node/node.exe",
		"node/node_modules/npm/bin/npm-cli.js",
		"dsh/node_modules/.bin/dsh.cmd",
		"uv/uv.exe",
		"python/python.exe",
		"bin/ffmpeg.exe",
		"llama/llama-server.exe",
		protocol.SmartTurnModelRelPath,
	} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		payload := []byte("old")
		if rel == protocol.SmartTurnModelRelPath {
			payload = []byte("pre-existing-smart-turn-onnx")
		}
		if err := os.WriteFile(p, payload, 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	node24Zip := makeTestZipBytes(t, map[string]string{
		"node-v24.24.0-win-x64/node.exe":                        "node24-bin",
		"node-v24.24.0-win-x64/node_modules/npm/bin/npm-cli.js": "npm24-cli",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "node24.zip", time.Now(), bytes.NewReader(node24Zip))
	}))
	defer srv.Close()

	var beforeUpgradeCalled atomic.Bool
	var afterDSHCalled atomic.Bool
	var profileReady atomic.Bool

	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, _ []string, _ string, name string, args ...string) ([]byte, error) {
			if len(args) == 1 && args[0] == "-v" {
				raw, _ := os.ReadFile(name)
				if string(raw) == "node24-bin" {
					return []byte("v24.24.0"), nil
				}
				return []byte("v22.18.0"), nil
			}
			return []byte("ok"), nil
		},
	}

	mgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        rtDir,
		DSHHome:           dshHome,
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		BeforeNodeUpgrade: func() {
			beforeUpgradeCalled.Store(true)
		},
		CheckDSHProfileReady: func() bool {
			return profileReady.Load()
		},
		AfterDSHBootstrap: func(_ context.Context, _ bool, _ func(int, string)) error {
			afterDSHCalled.Store(true)
			profileReady.Store(true)
			return nil
		},
		RuntimeCatalog: []CatalogItem{
			{
				ID:              protocol.RuntimeIDNode,
				Kind:            KindRuntime,
				Name:            "Node 24",
				Version:         "v24.24.0",
				DownloadURL:     srv.URL + "/node24.zip",
				SHA256:          sha256Hex(node24Zip),
				RequireChecksum: true,
				RelPath:         "_downloads/node24.zip",
				ExtractSubdir:   "node",
				StripTopFolder:  true,
				VerifyRelBin:    "node/node.exe",
			},
			{
				ID:           protocol.RuntimeIDSmartTurn,
				Kind:         KindRuntime,
				Name:         "Smart Turn v3.2",
				Version:      "v3.2-cpu",
				SHA256:       sha256Hex([]byte("pre-existing-smart-turn-onnx")),
				RelPath:      protocol.SmartTurnModelRelPath,
				VerifyRelBin: protocol.SmartTurnModelRelPath,
			},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("start bootstrap: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" {
		t.Fatalf("unexpected bootstrap error: %+v", res)
	}
	if !beforeUpgradeCalled.Load() {
		t.Fatalf("expected BeforeNodeUpgrade hook to run before upgrading v22.18.0 -> v24.24.0")
	}
	if !afterDSHCalled.Load() {
		t.Fatalf("expected AfterDSHBootstrap callback to initialize missing companion profile")
	}
	if res.Steps[0].Status != "done" || res.Steps[1].Status != "done" {
		t.Fatalf("expected node upgrade & dsh profile init both done, got %+v", res.Steps[:2])
	}
	gotNode, err := os.ReadFile(filepath.Join(rtDir, "node", "node.exe"))
	if err != nil || string(gotNode) != "node24-bin" {
		t.Fatalf("expected portable node.exe replaced with v24.24.0 payload, got %q err=%v", string(gotNode), err)
	}
}

func TestRuntimeBootstrapCancelFailureSanitizeAndMutex(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	nodeZip := makeTestZipBytes(t, map[string]string{
		"node-v22/node.exe":                        "node-bin",
		"node-v22/node_modules/npm/bin/npm-cli.js": "npm-cli",
	})
	uvZip := makeTestZipBytes(t, map[string]string{
		"uv.exe": "uv-bin",
	})

	holdDownload := make(chan struct{})
	downloadStarted := make(chan struct{}, 1)
	var serveBadNode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node.zip":
			if serveBadNode.Load() {
				_, _ = w.Write([]byte("corrupted-zip-checksum-mismatch"))
				return
			}
			http.ServeContent(w, r, "node.zip", time.Now(), bytes.NewReader(nodeZip))
		case "/node-slow.zip":
			select {
			case downloadStarted <- struct{}{}:
			default:
			}
			select {
			case <-holdDownload:
			case <-r.Context().Done():
				return
			}
			http.ServeContent(w, r, "node.zip", time.Now(), bytes.NewReader(nodeZip))
		case "/uv.zip":
			http.ServeContent(w, r, "uv.zip", time.Now(), bytes.NewReader(uvZip))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Pre-populate unrelated parallel branches (uv, python, ffmpeg, llama, smart-turn) as ready
	// so this test isolates DSH cancel/sanitize/missing-bin and Node->DSH dependency blocking.
	for _, rel := range []string{
		"uv/uv.exe",
		"python/cpython-3.12/python.exe",
		"bin/ffmpeg.exe",
		"llama/llama-server.exe",
	} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("ready-stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	stStubPayload := []byte("smart-turn-cancel-test-stub")
	stStubPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(stStubPath), 0o755); err != nil {
		t.Fatalf("mkdir smart-turn: %v", err)
	}
	if err := os.WriteFile(stStubPath, stStubPayload, 0o644); err != nil {
		t.Fatalf("write smart-turn: %v", err)
	}

	// 1. Mid-step cancel + idempotent duplicate bootstrap + component-level mutex with single runtime download.
	dshStarted := make(chan struct{}, 1)
	var runnerMode atomic.Int32 // 0=block-until-cancel, 1=fail-with-secrets, 2=exit0-missing-bin
	runner := &stubBootstrapRunner{
		fn: func(ctx context.Context, _ []string, _ string, _ string, args ...string) ([]byte, error) {
			if len(args) == 1 && (args[0] == "-v" || args[0] == "--version" || args[0] == "-version") {
				if args[0] == "-v" {
					return []byte("v24.24.0"), nil
				}
				return []byte("v1.0.0"), nil
			}
			switch runnerMode.Load() {
			case 0:
				select {
				case dshStarted <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return nil, ctx.Err()
			case 1:
				longCN := strings.Repeat("代理鉴权失败日志", 30)
				msg := "npm ERR! proxy https://alice:s3cr3tPass@proxy.corp:8080 failed Bearer topsecret-jwt api_key=sk-99999 " + longCN
				return []byte(msg), errors.New("exit status 1")
			default:
				return []byte("ok but wrote nothing"), nil
			}
		},
	}

	mgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        rtDir,
		DSHHome:           dshHome,
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		RuntimeCatalog: []CatalogItem{
			{
				ID:              protocol.RuntimeIDNode,
				Kind:            KindRuntime,
				Name:            "Node",
				Version:         "v24.24.0",
				DownloadURL:     srv.URL + "/node.zip",
				SHA256:          sha256Hex(nodeZip),
				RequireChecksum: true,
				RelPath:         "_downloads/node.zip",
				ExtractSubdir:   "node",
				StripTopFolder:  true,
				VerifyRelBin:    "node/node.exe",
			},
			{
				ID:              protocol.RuntimeIDUV,
				Kind:            KindRuntime,
				Name:            "uv",
				Version:         "0.13.16",
				DownloadURL:     srv.URL + "/uv.zip",
				SHA256:          sha256Hex(uvZip),
				RequireChecksum: true,
				RelPath:         "_downloads/uv.zip",
				ExtractSubdir:   "uv",
				StripTopFolder:  false,
				VerifyRelBin:    "uv/uv.exe",
			},
			{
				ID:           protocol.RuntimeIDSmartTurn,
				Kind:         KindRuntime,
				Name:         "Smart Turn",
				Version:      "v3.2-cpu",
				SHA256:       sha256Hex(stStubPayload),
				RelPath:      protocol.SmartTurnModelRelPath,
				VerifyRelBin: protocol.SmartTurnModelRelPath,
			},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("start bootstrap for cancel test: %v", err)
	}
	select {
	case <-dshStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for DSH step to start")
	}

	// Duplicate bootstrap must be idempotent: no error, running chains are not restarted.
	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("expected duplicate bootstrap to be an idempotent no-op, got %v", err)
	}
	// Single runtime download must be blocked for the component whose install chain is running.
	if err := mgr.StartDownload(context.Background(), KindRuntime, protocol.RuntimeIDNode, false); !errors.Is(err, ErrAlreadyDownloading) {
		t.Fatalf("expected ErrAlreadyDownloading when single runtime download conflicts with running node chain, got %v", err)
	}

	if ok := mgr.CancelRuntimeBootstrap(); !ok {
		t.Fatalf("expected CancelRuntimeBootstrap to return true while active")
	}
	cancelRes := waitBootstrapDone(t, mgr)
	if cancelRes.Active || !cancelRes.Cancelled || cancelRes.Error != "" {
		t.Fatalf("expected clean cancelled bootstrap status, got %+v", cancelRes)
	}
	if cancelRes.Steps[1].Status != "cancelled" {
		t.Fatalf("expected step 1 (DSH) cancelled, got %+v", cancelRes.Steps)
	}
	if ok := mgr.CancelRuntimeBootstrap(); ok {
		t.Fatalf("expected CancelRuntimeBootstrap to return false when idle")
	}

	// 2. Subprocess non-zero exit must sanitize proxy creds/tokens and preserve valid UTF-8.
	runnerMode.Store(1)
	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("start bootstrap for sanitize test: %v", err)
	}
	failRes := waitBootstrapDone(t, mgr)
	if failRes.Active || failRes.Cancelled || failRes.Error == "" {
		t.Fatalf("expected failed bootstrap with sanitized error, got %+v", failRes)
	}
	if failRes.Steps[1].Status != "failed" {
		t.Fatalf("expected step 1 (DSH) failed, got %+v", failRes.Steps)
	}
	for _, secret := range []string{"s3cr3tPass", "topsecret-jwt", "sk-99999"} {
		if strings.Contains(failRes.Error, secret) || strings.Contains(failRes.Steps[1].Error, secret) {
			t.Fatalf("secret %q leaked in bootstrap error: %q", secret, failRes.Error)
		}
	}
	if !utf8.ValidString(failRes.Error) || !utf8.ValidString(failRes.Steps[1].Error) {
		t.Fatalf("truncated UTF-8 error is invalid: %q", failRes.Error)
	}

	// 3. Subprocess exit 0 without producing target executable must fail DSH step.
	runnerMode.Store(2)
	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("start bootstrap for missing-bin test: %v", err)
	}
	missingRes := waitBootstrapDone(t, mgr)
	if missingRes.Error == "" || missingRes.Steps[1].Status != "failed" {
		t.Fatalf("expected step 1 failed on missing binary, got %+v", missingRes)
	}

	// 4. SHA256 mismatch on Step 0 (Node) must fail and halt dependent Step 1 (DSH).
	_ = os.RemoveAll(filepath.Join(rtDir, "node"))
	serveBadNode.Store(true)
	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("start bootstrap for sha256 mismatch test: %v", err)
	}
	shaRes := waitBootstrapDone(t, mgr)
	if shaRes.Error == "" || shaRes.Steps[0].Status != "failed" || shaRes.Steps[1].Status != "pending" {
		t.Fatalf("expected step 0 failed on checksum mismatch and dependent step 1 pending, got %+v", shaRes)
	}
	serveBadNode.Store(false)

	// 5. A running single-component download no longer blocks StartRuntimeBootstrap (chains are isolated);
	// the chain step waits for that download to finish before probing and skipping the same component.
	slowMgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        filepath.Join(root, ".runtime-slow"),
		DSHHome:           dshHome,
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		RuntimeCatalog: []CatalogItem{
			{
				ID:              protocol.RuntimeIDNode,
				Kind:            KindRuntime,
				Name:            "Node",
				Version:         "v22.18.0",
				DownloadURL:     srv.URL + "/node-slow.zip",
				SHA256:          sha256Hex(nodeZip),
				RequireChecksum: true,
				RelPath:         "_downloads/node.zip",
				ExtractSubdir:   "node",
				StripTopFolder:  true,
				VerifyRelBin:    "node/node.exe",
			},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := slowMgr.StartDownload(context.Background(), KindRuntime, protocol.RuntimeIDNode, false); err != nil {
		t.Fatalf("start slow single runtime download: %v", err)
	}
	select {
	case <-downloadStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for slow download")
	}
	if err := slowMgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("expected StartRuntimeBootstrap to proceed while single runtime download is active, got %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		st := slowMgr.BootstrapStatus()
		if st.Active && st.Steps[0].Status == "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected node step running/waiting while single download is active, got %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(holdDownload)
	singleDone := waitDownloadDone(t, slowMgr, KindRuntime, protocol.RuntimeIDNode)
	if singleDone.Error != "" {
		t.Fatalf("single runtime download failed: %+v", singleDone)
	}
	slowRes := waitBootstrapDone(t, slowMgr)
	if slowRes.Steps[0].Status != "skipped" {
		t.Fatalf("expected node step to skip after waiting for active single download, got %+v", slowRes.Steps[0])
	}
	slowMgr.Shutdown()

	// 6. StartRuntimeBootstrap after Shutdown must return ErrShuttingDown.
	if err := slowMgr.StartRuntimeBootstrap(false); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("expected ErrShuttingDown after Shutdown, got %v", err)
	}

	// 7. Bounded tail buffer caps memory at maxBytes and keeps the latest tail bytes.
	tail := newCappedTailBuffer(16)
	_, _ = tail.Write([]byte("0123456789"))
	_, _ = tail.Write([]byte("ABCDEFGHIJKLMN"))
	if got := string(tail.Bytes()); got != "89ABCDEFGHIJKLMN" {
		t.Fatalf("unexpected capped tail buffer content: %q", got)
	}
}

func TestRuntimeBootstrapMirrorFallbackAndSmartErrorSummary(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	nodeZip := makeTestZipBytes(t, map[string]string{
		"node-v22/node.exe":                        "node-bin",
		"node-v22/node_modules/npm/bin/npm-cli.js": "npm-cli",
	})
	uvZip := makeTestZipBytes(t, map[string]string{
		"uv.exe": "uv-bin",
	})
	ffmpegZip := makeTestZipBytes(t, map[string]string{
		"ffmpeg-9.1/bin/ffmpeg.exe": "ffmpeg-bin",
	})
	llamaZip := makeTestZipBytes(t, map[string]string{
		"llama-server.exe": "llama-bin",
	})
	smartTurnOnnx := []byte("smart-turn-mirror-test-onnx")

	var mirrorHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mirror-node.zip":
			mirrorHits.Add(1)
			http.Error(w, "bad gateway", http.StatusBadGateway)
		case "/node.zip":
			http.ServeContent(w, r, "node.zip", time.Now(), bytes.NewReader(nodeZip))
		case "/uv.zip":
			http.ServeContent(w, r, "uv.zip", time.Now(), bytes.NewReader(uvZip))
		case "/ffmpeg.zip":
			http.ServeContent(w, r, "ffmpeg.zip", time.Now(), bytes.NewReader(ffmpegZip))
		case "/llama.zip":
			http.ServeContent(w, r, "llama.zip", time.Now(), bytes.NewReader(llamaZip))
		case "/smart-turn.onnx":
			http.ServeContent(w, r, "smart-turn.onnx", time.Now(), bytes.NewReader(smartTurnOnnx))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var dshAttempt, pyAttempt atomic.Int32
	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, env []string, _ string, name string, args ...string) ([]byte, error) {
			if strings.HasSuffix(name, "node.exe") {
				n := dshAttempt.Add(1)
				if n == 1 {
					// First attempt must target domestic npmmirror registry.
					hasMirrorFlag := false
					for _, a := range args {
						if a == "--registry="+npmMirrorRegistry {
							hasMirrorFlag = true
						}
					}
					if !hasMirrorFlag {
						return nil, errors.New("expected --registry=" + npmMirrorRegistry + " on mirror attempt")
					}
					return []byte("mirror timeout"), errors.New("exit status 1")
				}
				// Fallback attempt must drop mirror flag and succeed.
				for _, a := range args {
					if strings.HasPrefix(a, "--registry=") {
						return nil, errors.New("unexpected --registry on official fallback attempt")
					}
				}
				dshBin := filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh.cmd")
				if err := os.MkdirAll(filepath.Dir(dshBin), 0o755); err != nil {
					return nil, err
				}
				return []byte("installed dsh"), os.WriteFile(dshBin, []byte("dsh"), 0o755)
			}
			if strings.HasSuffix(name, "uv.exe") && len(args) >= 2 && args[0] == "python" {
				envMap := map[string]string{}
				for _, kv := range env {
					if k, v, ok := strings.Cut(kv, "="); ok {
						envMap[k] = v
					}
				}
				n := pyAttempt.Add(1)
				switch n {
				case 1:
					if envMap["UV_PYTHON_INSTALL_MIRROR"] != uvPythonMirrorNPMMirror {
						return nil, errors.New("expected npmmirror python mirror on attempt 1")
					}
					return []byte("tag missing on npmmirror"), errors.New("exit status 1")
				case 2:
					if envMap["UV_PYTHON_INSTALL_MIRROR"] != uvPythonMirrorNJU {
						return nil, errors.New("expected nju python mirror on attempt 2")
					}
					return []byte("tag missing on nju"), errors.New("exit status 1")
				default:
					if envMap["UV_PYTHON_INSTALL_MIRROR"] != "" {
						return nil, errors.New("expected no mirror env on official fallback")
					}
					pyBin := filepath.Join(rtDir, "python", "cpython-3.12", "python.exe")
					if err := os.MkdirAll(filepath.Dir(pyBin), 0o755); err != nil {
						return nil, err
					}
					return []byte("installed python"), os.WriteFile(pyBin, []byte("py"), 0o755)
				}
			}
			return nil, errors.New("unexpected command")
		},
	}

	mgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        rtDir,
		DSHHome:           dshHome,
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		RuntimeCatalog: []CatalogItem{
			{
				ID:              protocol.RuntimeIDNode,
				Kind:            KindRuntime,
				Name:            "Node",
				Version:         "v22.18.0",
				DownloadURL:     srv.URL + "/node.zip",
				MirrorURLs:      []string{srv.URL + "/mirror-node.zip"},
				SHA256:          sha256Hex(nodeZip),
				RequireChecksum: true,
				RelPath:         "_downloads/node.zip",
				ExtractSubdir:   "node",
				StripTopFolder:  true,
				VerifyRelBin:    "node/node.exe",
			},
			{
				ID:              protocol.RuntimeIDUV,
				Kind:            KindRuntime,
				Name:            "uv",
				Version:         "0.13.16",
				DownloadURL:     srv.URL + "/uv.zip",
				SHA256:          sha256Hex(uvZip),
				RequireChecksum: true,
				RelPath:         "_downloads/uv.zip",
				ExtractSubdir:   "uv",
				StripTopFolder:  false,
				VerifyRelBin:    "uv/uv.exe",
			},
			{
				ID:                protocol.RuntimeIDFFmpeg,
				Kind:              KindRuntime,
				Name:              "FFmpeg",
				Version:           "9.1",
				DownloadURL:       srv.URL + "/ffmpeg.zip",
				SHA256:            sha256Hex(ffmpegZip),
				RequireChecksum:   true,
				RelPath:           "_downloads/ffmpeg.zip",
				ExtractSubdir:     "bin",
				StripTopFolder:    true,
				ExtractOnlyPrefix: "bin/",
				VerifyRelBin:      "bin/ffmpeg.exe",
			},
			{
				ID:              protocol.RuntimeIDLlama,
				Kind:            KindRuntime,
				Name:            "llama.cpp",
				Version:         "b13385",
				DownloadURL:     srv.URL + "/llama.zip",
				SHA256:          sha256Hex(llamaZip),
				RequireChecksum: true,
				RelPath:         "_downloads/llama.zip",
				ExtractSubdir:   "llama",
				StripTopFolder:  false,
				VerifyRelBin:    "llama/llama-server.exe",
			},
			{
				ID:              protocol.RuntimeIDSmartTurn,
				Kind:            KindRuntime,
				Name:            "Smart Turn v3.2",
				Version:         "v3.2-cpu",
				DownloadURL:     srv.URL + "/smart-turn.onnx",
				SHA256:          sha256Hex(smartTurnOnnx),
				RequireChecksum: true,
				RelPath:         protocol.SmartTurnModelRelPath,
				VerifyRelBin:    protocol.SmartTurnModelRelPath,
			},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if err := mgr.StartRuntimeBootstrap(true); err != nil {
		t.Fatalf("start mirror bootstrap: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || mirrorHits.Load() == 0 || dshAttempt.Load() != 2 || pyAttempt.Load() != 3 {
		t.Fatalf("expected mirror fallback chain to succeed (mirrorHits=%d dsh=%d py=%d), got %+v",
			mirrorHits.Load(), dshAttempt.Load(), pyAttempt.Load(), res)
	}

	// Smart error summary must skip npm boilerplate log path, bare "npm error" lines & notices while redacting credentials.
	rawNpm := "npm error Error: proxy https://u:pass99@proxy.local:8080 failed\nnpm error\nnpm notice New major version of npm available!\nnpm error A complete log of this run can be found in: C:\\tmp\\debug.log\n"
	summary := summarizeCmdOutput([]byte(rawNpm))
	if strings.Contains(summary, "complete log") || strings.Contains(summary, "pass99") || !strings.Contains(summary, "proxy https://***:***@proxy.local:8080 failed") {
		t.Fatalf("unexpected smart command summary: %q", summary)
	}

	// Model StartDownload(KindModel, ..., useMirror=true) with corrupted/partial mirror payload must clean stale .part and fall back to official URL.
	modelPayload := []byte("verified-official-model-weights-1234567890")
	var modelMirrorHits atomic.Int32
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mirror-model.bin":
			modelMirrorHits.Add(1)
			// Return wrong content so downloadFile actually writes a .part file and fails SHA256 verification.
			_, _ = w.Write([]byte("corrupted-mirror-stream"))
		case "/official-model.bin":
			http.ServeContent(w, r, "official-model.bin", time.Now(), bytes.NewReader(modelPayload))
		default:
			http.NotFound(w, r)
		}
	}))
	defer modelSrv.Close()

	modelMgr, _ := newTestManager(t, []CatalogItem{
		{
			ID:              "test-mirror-model",
			Kind:            KindModel,
			Slot:            "stt",
			Name:            "Mirror Model",
			Version:         "v1",
			DownloadURL:     modelSrv.URL + "/official-model.bin",
			MirrorURLs:      []string{modelSrv.URL + "/mirror-model.bin"},
			SHA256:          sha256Hex(modelPayload),
			RequireChecksum: true,
			RelPath:         "stt/mirror-model.bin",
		},
	}, nil)
	if err := modelMgr.StartDownload(context.Background(), KindModel, "test-mirror-model", true); err != nil {
		t.Fatalf("start model mirror fallback download: %v", err)
	}
	waitDownloadDone(t, modelMgr, KindModel, "test-mirror-model")
	if modelMirrorHits.Load() == 0 {
		t.Fatalf("expected mirror URL to be attempted before fallback")
	}
	modelList, err := modelMgr.ListModels(context.Background())
	if err != nil || len(modelList.Items) != 1 || modelList.Items[0].Status != "ready" {
		t.Fatalf("expected model ready after mirror fallback, got %+v err=%v", modelList, err)
	}

	// Atomic gzip single-file extraction (via extractRuntimeArchiveSafe), overwrite existing corrupted binary, path-traversal guard & bomb cap with zero residue.
	gzDir := t.TempDir()
	gzPath := filepath.Join(gzDir, "ffmpeg.gz")
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte("ffmpeg-static-payload"))
	_ = gw.Close()
	if err := os.WriteFile(gzPath, gzBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write test gz: %v", err)
	}

	// Pre-place a corrupted binary to prove overwrite works atomically.
	targetBin := filepath.Join(gzDir, "bin", "ffmpeg.exe")
	if err := os.MkdirAll(filepath.Dir(targetBin), 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	if err := os.WriteFile(targetBin, []byte("corrupted-old-ffmpeg"), 0o755); err != nil {
		t.Fatalf("write corrupted bin: %v", err)
	}
	if err := extractRuntimeArchiveSafe(context.Background(), gzPath, gzDir, CatalogItem{
		ID:           protocol.RuntimeIDFFmpeg,
		VerifyRelBin: "bin/ffmpeg.exe",
	}); err != nil {
		t.Fatalf("extractRuntimeArchiveSafe gzip overwrite: %v", err)
	}
	gotPayload, err := os.ReadFile(targetBin)
	if err != nil || string(gotPayload) != "ffmpeg-static-payload" {
		t.Fatalf("unexpected extracted gzip payload: %q err=%v", string(gotPayload), err)
	}

	// Path traversal in VerifyRelBin must be rejected.
	if err := extractRuntimeArchiveSafe(context.Background(), gzPath, gzDir, CatalogItem{
		ID:           protocol.RuntimeIDFFmpeg,
		VerifyRelBin: "../escape.exe",
	}); err == nil {
		t.Fatalf("expected path traversal rejection for VerifyRelBin ../escape.exe")
	}

	// Bomb cap failure must leave neither target binary nor .staging-gz-* temporary files.
	bombDir := filepath.Join(gzDir, "bomb")
	bombTarget := filepath.Join(bombDir, "too-big.exe")
	if err := extractGzipSingleFileSafe(context.Background(), gzPath, bombTarget, 5); !errors.Is(err, ErrZipLimitExceeded) {
		t.Fatalf("expected ErrZipLimitExceeded on gzip bomb cap, got %v", err)
	}
	if _, statErr := os.Stat(bombTarget); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected no target binary after bomb cap failure, got err=%v", statErr)
	}
	if entries, _ := os.ReadDir(bombDir); len(entries) != 0 {
		t.Fatalf("expected zero leftover staging files after bomb cap failure, found %d", len(entries))
	}
}

func makeDeterministicNonRepeatingPayload(size int) []byte {
	out := make([]byte, size)
	var x uint32 = 0x9e3779b9
	for i := range out {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		out[i] = byte(x)
	}
	return out
}

func TestParallelRangeDownloadResumeStallFallbackAndProxyBypass(t *testing.T) {
	ctx := context.Background()
	payload := makeDeterministicNonRepeatingPayload(512 * 1024)
	expectedHash := sha256Hex(payload)

	// 1. Verify 6-way parallel HTTP Range download assembles exact payload and cleans .part + .part.meta.
	var (
		reqMu        sync.Mutex
		rangeHeaders []string
		bytesServed  atomic.Int64
	)
	parallelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := r.Header.Get("Range")
		reqMu.Lock()
		rangeHeaders = append(rangeHeaders, hdr)
		reqMu.Unlock()
		cw := &countingResponseWriter{ResponseWriter: w, counter: &bytesServed}
		http.ServeContent(cw, r, "weights.bin", time.Now(), bytes.NewReader(payload))
	}))
	defer parallelSrv.Close()

	workDir := t.TempDir()
	destParallel := filepath.Join(workDir, "parallel.bin")
	opts := downloadOptions{
		parallelThreshold: 64 * 1024,
		parallelWorkers:   6,
		stallTimeout:      3 * time.Second,
	}
	gotHash, err := downloadFileWithOptions(ctx, parallelSrv.Client(), parallelSrv.URL+"/weights.bin", destParallel, expectedHash, true, nil, opts)
	if err != nil || gotHash != expectedHash {
		t.Fatalf("parallel download failed: err=%v hash=%q want=%q", err, gotHash, expectedHash)
	}
	gotBytes, err := os.ReadFile(destParallel)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("parallel payload mismatch: err=%v len=%d", err, len(gotBytes))
	}
	reqMu.Lock()
	boundedRanges := 0
	for _, h := range rangeHeaders {
		if strings.HasPrefix(h, "bytes=") && !strings.HasSuffix(h, "-") {
			boundedRanges++
		}
	}
	totalRangeReqs := len(rangeHeaders)
	reqMu.Unlock()
	if totalRangeReqs < 6 || boundedRanges < 5 {
		t.Fatalf("expected 6-way parallel Range requests (>=5 bounded), got total=%d bounded=%d headers=%v", totalRangeReqs, boundedRanges, rangeHeaders)
	}
	for _, leftover := range []string{destParallel + ".part", destParallel + ".part.meta"} {
		if _, statErr := os.Stat(leftover); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected %s cleaned up after finalization, err=%v", leftover, statErr)
		}
	}

	// 2. Verify mid-download cancellation preserves .part & .part.meta, and resume only fetches remaining bytes (zero sleep sync).
	var (
		pauseMode    atomic.Bool
		servedRound2 atomic.Int64
	)
	pauseMode.Store(true)
	resumeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pauseMode.Load() {
			rStart, rEnd, ok := parseSimpleTestRange(r.Header.Get("Range"), int64(len(payload)))
			if !ok {
				http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			chunkEnd := rStart + 16*1024 - 1
			if chunkEnd > rEnd {
				chunkEnd = rEnd
			}
			w.Header().Set("Content-Range", formatTestContentRange(rStart, rEnd, int64(len(payload))))
			w.Header().Set("Content-Length", formatInt64(rEnd-rStart+1))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[rStart : chunkEnd+1])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
			return
		}
		cw := &countingResponseWriter{ResponseWriter: w, counter: &servedRound2}
		http.ServeContent(cw, r, "weights.bin", time.Now(), bytes.NewReader(payload))
	}))
	defer resumeSrv.Close()

	destResume := filepath.Join(workDir, "resume.bin")
	cancelCtx, cancelRun := context.WithCancel(ctx)
	progressSeen := make(chan struct{}, 1)
	runErrCh := make(chan error, 1)
	go func() {
		_, dErr := downloadFileWithOptions(cancelCtx, resumeSrv.Client(), resumeSrv.URL+"/weights.bin", destResume, expectedHash, true, func(downloaded, _ int64) {
			if downloaded > 0 {
				select {
				case progressSeen <- struct{}{}:
				default:
				}
			}
		}, opts)
		runErrCh <- dErr
	}()
	select {
	case <-progressSeen:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for round 1 written progress")
	}
	cancelRun()
	if dErr := <-runErrCh; dErr == nil {
		t.Fatalf("expected error on cancelled parallel download")
	}
	meta, ok := loadValidPartMeta(destResume+".part.meta", destResume+".part")
	if !ok {
		t.Fatalf("expected valid .part.meta preserved after cancellation")
	}
	var savedBytes int64
	for _, seg := range meta.Segments {
		savedBytes += seg.Written
	}
	if savedBytes == 0 || savedBytes >= int64(len(payload)) {
		t.Fatalf("expected partial saved progress in .part.meta, got %d of %d", savedBytes, len(payload))
	}

	pauseMode.Store(false)
	gotHash2, err := downloadFileWithOptions(ctx, resumeSrv.Client(), resumeSrv.URL+"/weights.bin", destResume, expectedHash, true, nil, opts)
	if err != nil || gotHash2 != expectedHash {
		t.Fatalf("resumed parallel download failed: err=%v hash=%q", err, gotHash2)
	}
	expectedRemaining := int64(len(payload)) - savedBytes
	if servedRound2.Load() != expectedRemaining {
		t.Fatalf("expected resume to transfer only remaining %d bytes (saved=%d), actually transferred %d", expectedRemaining, savedBytes, servedRound2.Load())
	}
	resumedBytes, err := os.ReadFile(destResume)
	if err != nil || !bytes.Equal(resumedBytes, payload) {
		t.Fatalf("resumed payload mismatch: err=%v len=%d", err, len(resumedBytes))
	}

	// 2b. Verify .part.meta self-heals instead of locking the slot when server returns 200 OK (no Range) or 416/size mismatch,
	// and verify loadValidPartMeta rejects truncated .part files and excessive segment counts.
	noRangeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", formatInt64(int64(len(payload))))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer noRangeSrv.Close()

	destSelfHeal200 := filepath.Join(workDir, "selfheal-200.bin")
	staleMeta, _ := buildInitialPartMeta(0, int64(len(payload)), 6)
	staleMeta.Segments[0].Written = 8 * 1024
	if err := os.WriteFile(destSelfHeal200+".part", payload[:8*1024], 0o644); err != nil {
		t.Fatalf("seed stale .part: %v", err)
	}
	if err := savePartMetaAtomic(destSelfHeal200+".part.meta", &staleMeta); err != nil {
		t.Fatalf("seed stale .part.meta: %v", err)
	}
	gotHeal200, err := downloadFileWithOptions(ctx, noRangeSrv.Client(), noRangeSrv.URL+"/no-range", destSelfHeal200, expectedHash, true, nil, opts)
	if err != nil || gotHeal200 != expectedHash {
		t.Fatalf("expected .part.meta to self-heal on 200 OK server, err=%v hash=%q", err, gotHeal200)
	}

	// Seed stale .part.meta with mismatched TotalBytes against a Range server -> must self-heal via offset=0 fallback.
	destSelfHeal416 := filepath.Join(workDir, "selfheal-mismatch.bin")
	mismatchMeta, _ := buildInitialPartMeta(0, int64(len(payload))+4096, 6)
	mismatchMeta.Segments[0].Written = 4096
	if err := os.WriteFile(destSelfHeal416+".part", payload[:4096], 0o644); err != nil {
		t.Fatalf("seed mismatch .part: %v", err)
	}
	if err := savePartMetaAtomic(destSelfHeal416+".part.meta", &mismatchMeta); err != nil {
		t.Fatalf("seed mismatch .part.meta: %v", err)
	}
	gotHealMismatch, err := downloadFileWithOptions(ctx, parallelSrv.Client(), parallelSrv.URL+"/weights.bin", destSelfHeal416, expectedHash, true, nil, opts)
	if err != nil || gotHealMismatch != expectedHash {
		t.Fatalf("expected .part.meta to self-heal on totalBytes mismatch, err=%v hash=%q", err, gotHealMismatch)
	}

	// Verify loadValidPartMeta rejects truncated .part (size < maxWrittenEnd) and segment count > maxPartMetaSegments.
	truncPart := filepath.Join(workDir, "trunc-meta.part")
	truncMetaPath := truncPart + ".meta"
	if err := os.WriteFile(truncPart, payload[:1024], 0o644); err != nil {
		t.Fatalf("seed trunc part: %v", err)
	}
	badTruncMeta := partMeta{
		TotalBytes: 65536,
		Segments: []partSegment{
			{Start: 0, End: 32767, Written: 0},
			{Start: 32768, End: 65535, Written: 4096},
		},
	}
	if err := savePartMetaAtomic(truncMetaPath, &badTruncMeta); err != nil {
		t.Fatalf("save bad trunc meta: %v", err)
	}
	if _, ok := loadValidPartMeta(truncMetaPath, truncPart); ok {
		t.Fatalf("expected loadValidPartMeta to reject .part shorter than recorded maxWrittenEnd")
	}
	tooManySegs := make([]partSegment, maxPartMetaSegments+2)
	for i := range tooManySegs {
		tooManySegs[i] = partSegment{Start: int64(i), End: int64(i), Written: 0}
	}
	if err := savePartMetaAtomic(truncMetaPath, &partMeta{TotalBytes: int64(len(tooManySegs)), Segments: tooManySegs}); err != nil {
		t.Fatalf("save tooManySegs meta: %v", err)
	}
	if _, ok := loadValidPartMeta(truncMetaPath, truncPart); ok {
		t.Fatalf("expected loadValidPartMeta to reject >%d segments", maxPartMetaSegments)
	}

	// 3. Verify pre-existing single-stream .part (no .part.meta) upgrades cleanly to parallel resume without re-downloading prefix.
	reqMu.Lock()
	rangeHeaders = nil
	reqMu.Unlock()
	bytesServed.Store(0)
	destUpgrade := filepath.Join(workDir, "upgrade.bin")
	prefixLen := 128 * 1024
	if err := os.WriteFile(destUpgrade+".part", payload[:prefixLen], 0o644); err != nil {
		t.Fatalf("write legacy single-stream .part: %v", err)
	}
	gotHash3, err := downloadFileWithOptions(ctx, parallelSrv.Client(), parallelSrv.URL+"/weights.bin", destUpgrade, expectedHash, true, nil, opts)
	if err != nil || gotHash3 != expectedHash {
		t.Fatalf("legacy .part parallel upgrade failed: err=%v", err)
	}
	reqMu.Lock()
	for _, h := range rangeHeaders {
		if strings.HasPrefix(h, "bytes=0-") {
			reqMu.Unlock()
			t.Fatalf("legacy single-stream prefix must not be re-downloaded, saw Range %q", h)
		}
	}
	reqMu.Unlock()
	upgradedBytes, err := os.ReadFile(destUpgrade)
	if err != nil || !bytes.Equal(upgradedBytes, payload) {
		t.Fatalf("upgraded payload mismatch: err=%v len=%d", err, len(upgradedBytes))
	}

	// 4. Verify 206 PARALLEL stall (both lead segment and non-lead segment) triggers ErrDownloadStalled via safe context cancel,
	// preserves valid .part.meta across mirrors, skips 503 mirror 2, and succeeds on mirror 3.
	var m1Hits, m2Hits, m3Hits atomic.Int32
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stalled-206":
			m1Hits.Add(1)
			rStart, rEnd, ok := parseSimpleTestRange(r.Header.Get("Range"), int64(len(payload)))
			if !ok {
				http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("Content-Range", formatTestContentRange(rStart, rEnd, int64(len(payload))))
			w.Header().Set("Content-Length", formatInt64(rEnd-rStart+1))
			w.WriteHeader(http.StatusPartialContent)
			chunkEnd := rStart + 4096
			if chunkEnd > rEnd+1 {
				chunkEnd = rEnd + 1
			}
			_, _ = w.Write(payload[rStart:chunkEnd])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			// Hang every parallel segment (lead and non-lead) until watchdog cancels request context.
			<-r.Context().Done()
		case "/unavailable":
			m2Hits.Add(1)
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		case "/good":
			m3Hits.Add(1)
			http.ServeContent(w, r, "weights.bin", time.Now(), bytes.NewReader(payload))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fallbackSrv.Close()

	destFallback := filepath.Join(workDir, "fallback.bin")
	stallOpts := downloadOptions{
		parallelThreshold: 64 * 1024,
		parallelWorkers:   6,
		stallTimeout:      150 * time.Millisecond,
	}
	fbItem := CatalogItem{
		ID:          "stall-fallback-item",
		Kind:        KindModel,
		DownloadURL: fallbackSrv.URL + "/good",
		MirrorURLs: []string{
			fallbackSrv.URL + "/stalled-206",
			fallbackSrv.URL + "/unavailable",
		},
		SHA256:          expectedHash,
		RequireChecksum: true,
	}
	gotHash4, err := downloadWithMirrorFallbackOpts(ctx, fallbackSrv.Client(), fbItem, true, destFallback, nil, nil, stallOpts)
	if err != nil || gotHash4 != expectedHash {
		t.Fatalf("parallel 206 stall multi-mirror fallback failed: err=%v", err)
	}
	if m1Hits.Load() < 2 || m2Hits.Load() == 0 || m3Hits.Load() == 0 {
		t.Fatalf("expected parallel 206 stall across multiple segments + ordered fallback, hits=(%d,%d,%d)", m1Hits.Load(), m2Hits.Load(), m3Hits.Load())
	}

	// 5. Verify production 6-way parallel download (>= 8 MiB) through public Manager.StartDownload has strictly monotonic progress,
	// throttled download reports live BytesPerSec > 0 and resets to 0 on completion, and DeleteModel removes .part.meta*.
	bigPayload := makeDeterministicNonRepeatingPayload(9 * 1024 * 1024)
	bigHash := sha256Hex(bigPayload)
	var bigRangeHits atomic.Int32
	speedPayload := makeDeterministicNonRepeatingPayload(128 * 1024)
	speedHash := sha256Hex(speedPayload)
	speedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big-9mb":
			if strings.HasPrefix(r.Header.Get("Range"), "bytes=") {
				bigRangeHits.Add(1)
			}
			http.ServeContent(w, r, "big.bin", time.Now(), bytes.NewReader(bigPayload))
		case "/slow-ok":
			w.Header().Set("Content-Length", formatInt64(int64(len(speedPayload))))
			w.WriteHeader(http.StatusOK)
			third := len(speedPayload) / 3
			_, _ = w.Write(speedPayload[:third])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(550 * time.Millisecond)
			_, _ = w.Write(speedPayload[third : 2*third])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(350 * time.Millisecond)
			_, _ = w.Write(speedPayload[2*third:])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer speedSrv.Close()

	speedMgr, speedRoot := newTestManager(t, []CatalogItem{
		{
			ID:              "big-parallel-model",
			Kind:            KindModel,
			Slot:            "tts",
			Name:            "Big Parallel Model",
			Version:         "v1",
			DownloadURL:     speedSrv.URL + "/big-9mb",
			SHA256:          bigHash,
			RequireChecksum: true,
			RelPath:         "tts/big.bin",
		},
		{
			ID:              "speed-model",
			Kind:            KindModel,
			Slot:            "stt",
			Name:            "Speed Model",
			Version:         "v1",
			DownloadURL:     speedSrv.URL + "/slow-ok",
			SHA256:          speedHash,
			RequireChecksum: true,
			RelPath:         "stt/speed.bin",
		},
	}, nil)

	// 5a. Public Manager.StartDownload on 9 MiB file exercises production >= 8 MiB 6-way parallel path.
	if err := speedMgr.StartDownload(ctx, KindModel, "big-parallel-model", false); err != nil {
		t.Fatalf("start big parallel download: %v", err)
	}
	var (
		prevBytes    int64
		bigCompleted bool
	)
	bigDeadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(bigDeadline) {
		p := speedMgr.snapshotProgress(KindModel, "big-parallel-model")
		if p.BytesDownloaded < prevBytes {
			t.Fatalf("progress regressed during 6-way parallel Manager download: %d -> %d", prevBytes, p.BytesDownloaded)
		}
		prevBytes = p.BytesDownloaded
		if !p.Active {
			if p.Error != "" || p.Percent != 100 {
				t.Fatalf("expected clean 9 MiB parallel completion, got %+v", p)
			}
			bigCompleted = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !bigCompleted {
		t.Fatalf("timed out waiting for 9 MiB parallel download through Manager")
	}
	if bigRangeHits.Load() < 6 {
		t.Fatalf("expected >=6 Range requests for 9 MiB Manager download, got %d", bigRangeHits.Load())
	}

	// 5b. Throttled Manager.StartDownload reports live BytesPerSec > 0 and resets to 0 upon completion.
	if err := speedMgr.StartDownload(ctx, KindModel, "speed-model", false); err != nil {
		t.Fatalf("start speed download: %v", err)
	}
	var (
		observedSpeed  int64
		speedCompleted bool
	)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p := speedMgr.snapshotProgress(KindModel, "speed-model")
		if p.BytesPerSec > observedSpeed {
			observedSpeed = p.BytesPerSec
		}
		if !p.Active {
			if p.Error != "" || p.BytesPerSec != 0 {
				t.Fatalf("expected clean finish with BytesPerSec reset to 0, got %+v", p)
			}
			speedCompleted = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !speedCompleted {
		t.Fatalf("timed out waiting for throttled speed download")
	}
	if observedSpeed <= 0 {
		t.Fatalf("expected positive live BytesPerSec during download, got %d", observedSpeed)
	}

	// Verify DeleteModel cleans up model, .part, .part.meta, and .part.meta.tmp.
	modelBase := filepath.Join(speedRoot, "models", "stt", "speed.bin")
	for _, extra := range []string{modelBase + ".part", modelBase + ".part.meta", modelBase + ".part.meta.tmp"} {
		if err := os.WriteFile(extra, []byte("tmp"), 0o644); err != nil {
			t.Fatalf("seed %s: %v", extra, err)
		}
	}
	if err := speedMgr.DeleteModel(ctx, "speed-model"); err != nil {
		t.Fatalf("DeleteModel failed: %v", err)
	}
	for _, p := range []string{modelBase, modelBase + ".part", modelBase + ".part.meta", modelBase + ".part.meta.tmp"} {
		if _, statErr := os.Stat(p); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected %s deleted by DeleteModel, err=%v", p, statErr)
		}
	}

	// 6. Verify domestic China CDNs strictly bypass any proxy env vars while overseas fallback hosts still honor explicit HTTPS_PROXY.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:19999")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:19999")
	client := defaultDownloadHTTPClient()
	tr, ok := client.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("expected defaultDownloadHTTPClient to configure *http.Transport with custom Proxy func")
	}
	directHosts := []string{
		"https://www.modelscope.cn/api/v1/models/Qwen/Qwen3-TTS-12Hz-0.6B-Base/repo",
		"https://www.modelscope.cn./api/v1/models/Qwen/Qwen3-TTS-12Hz-0.6B-Base/repo",
		"https://cdn-lfs-cn-1.modelscope.cn/prod/lfs-objects/18/0b/abc",
		"https://modelscope.oss-cn-beijing.aliyuncs.com/file.bin",
		"https://g.alicdn.com/asset.bin",
		"https://registry.npmmirror.com/mirrors/node/v22.18.0/node.zip",
		"https://pypi.tuna.tsinghua.edu.cn/packages/uv.whl",
		"https://mirrors.nju.edu.cn/github-release/python.tar.gz",
		"https://hf-mirror.com/Qwen/model.safetensors",
	}
	for _, raw := range directHosts {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse url %s: %v", raw, err)
		}
		proxyURL, err := tr.Proxy(&http.Request{URL: u})
		if err != nil || proxyURL != nil {
			t.Fatalf("domestic CDN %s must connect directly without proxy, got proxy=%v err=%v", raw, proxyURL, err)
		}
	}
	overseasHosts := []string{
		"https://huggingface.co/Qwen/Qwen3-TTS-12Hz-0.6B-Base/resolve/main/model.safetensors",
		"https://github.com/eugeneware/ffmpeg-static/releases/download/b6.1.1/ffmpeg-win32-x64.gz",
	}
	for _, raw := range overseasHosts {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse overseas url %s: %v", raw, err)
		}
		proxyURL, err := tr.Proxy(&http.Request{URL: u})
		if err != nil || proxyURL == nil || proxyURL.String() != "http://127.0.0.1:19999" {
			t.Fatalf("overseas fallback %s must honor explicit HTTPS_PROXY, got proxy=%v err=%v", raw, proxyURL, err)
		}
	}
}

type countingResponseWriter struct {
	http.ResponseWriter
	counter *atomic.Int64
}

func (c *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.counter.Add(int64(n))
	return n, err
}

func parseSimpleTestRange(hdr string, total int64) (int64, int64, bool) {
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimPrefix(hdr, "bytes=")
	startStr, endStr, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, false
	}
	start, err1 := strconv.ParseInt(startStr, 10, 64)
	if err1 != nil || start < 0 || start >= total {
		return 0, 0, false
	}
	var end int64
	if endStr == "" {
		end = total - 1
	} else {
		var err2 error
		end, err2 = strconv.ParseInt(endStr, 10, 64)
		if err2 != nil || end < start || end >= total {
			return 0, 0, false
		}
	}
	return start, end, true
}

func formatInt64(v int64) string {
	return strconv.FormatInt(v, 10)
}

func formatTestContentRange(start, end, total int64) string {
	return "bytes " + strconv.FormatInt(start, 10) + "-" + strconv.FormatInt(end, 10) + "/" + strconv.FormatInt(total, 10)
}

func TestFindModelByIDAndBeforeModelDeleteHook(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	modelsDir := filepath.Join(root, "models")
	target := filepath.Join(modelsDir, "llm", "qwen4b", "model.gguf")
	var beforeID string
	var afterID string
	var fileExistedInBefore bool
	var fileExistedInAfter bool
	var afterCanWriteDirLock bool
	var mgr *Manager
	mgr = NewManager(Config{
		BaseDir:          root,
		DefaultModelsDir: modelsDir,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		BeforeModelDelete: func(_, modelID string) {
			beforeID = modelID
			_, statErr := os.Stat(target)
			fileExistedInBefore = statErr == nil
		},
		AfterModelDelete: func(cbCtx context.Context, modelID string) {
			afterID = modelID
			_, statErr := os.Stat(target)
			fileExistedInAfter = statErr == nil
			// Prove dirMu was completely released before AfterModelDelete by acquiring dirMu.Lock() via SetModelsDir.
			altDir := filepath.Join(root, "models-alt")
			if _, err := mgr.SetModelsDir(cbCtx, altDir); err == nil {
				afterCanWriteDirLock = true
			}
		},
		ModelCatalog: []CatalogItem{
			{
				ID:            protocol.DefaultLLMModel4BID,
				Kind:          KindModel,
				Slot:          "llm",
				Name:          "Qwen 3.5 · 4B",
				SizeHintMB:    1,
				ContextWindow: 16384,
				MaxTokens:     1024,
				RelPath:       "llm/qwen4b/model.gguf",
			},
		},
	}, st, nil)
	t.Cleanup(mgr.Shutdown)

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("gguf-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	mv, ok, err := mgr.FindModelByID(ctx, protocol.DefaultLLMModel4BID)
	if err != nil || !ok || mv.Status != "ready" || mv.ContextWindow != 16384 || mv.LocalPath != target {
		t.Fatalf("FindModelByID unexpected result: mv=%+v ok=%v err=%v", mv, ok, err)
	}
	if _, found, err := mgr.FindModelByID(ctx, "does-not-exist"); err != nil || found {
		t.Fatalf("expected missing model to return ok=false, got found=%v err=%v", found, err)
	}

	if err := mgr.DeleteModel(ctx, protocol.DefaultLLMModel4BID); err != nil {
		t.Fatalf("DeleteModel failed: %v", err)
	}
	if beforeID != protocol.DefaultLLMModel4BID || !fileExistedInBefore {
		t.Fatalf("BeforeModelDelete must fire before file removal: beforeID=%q existed=%v", beforeID, fileExistedInBefore)
	}
	if afterID != protocol.DefaultLLMModel4BID || fileExistedInAfter || !afterCanWriteDirLock {
		t.Fatalf("AfterModelDelete must fire after file removal and dirMu release: afterID=%q existed=%v canWriteDirLock=%v", afterID, fileExistedInAfter, afterCanWriteDirLock)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("expected model file deleted after DeleteModel, stat err=%v", err)
	}
}

func TestLargeChunkWorkStealingSingleSegmentRetryVerifyPhaseAndResumableInspect(t *testing.T) {
	ctx := context.Background()
	payload := makeDeterministicNonRepeatingPayload(512 * 1024) // 512 KiB split into 8 x 64 KiB fixed chunks
	expectedHash := sha256Hex(payload)

	var (
		seg1Failures atomic.Int32
		totalHits    atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalHits.Add(1)
		rangeHdr := r.Header.Get("Range")
		// Inject 2 transient HTTP 503 failures specifically on chunk #1 (offset 65536) to verify
		// isolated per-chunk retry without cancelling sibling workers.
		if strings.HasPrefix(rangeHdr, "bytes=65536-") && seg1Failures.Add(1) <= 2 {
			http.Error(w, "transient cdn error", http.StatusServiceUnavailable)
			return
		}
		http.ServeContent(w, r, "large.gguf", time.Now(), bytes.NewReader(payload))
	}))
	defer srv.Close()

	workDir := t.TempDir()
	dest := filepath.Join(workDir, "large.gguf")
	var (
		phaseMu        sync.Mutex
		sawVerifyStart bool
		sawVerifyFull  bool
	)
	opts := downloadOptions{
		parallelThreshold: 64 * 1024,
		chunkThreshold:    128 * 1024,
		largeChunkSize:    64 * 1024,
		parallelWorkers:   4,
		stallTimeout:      2 * time.Second,
		segmentRetries:    3,
		retryBaseDelay:    15 * time.Millisecond,
		onPhase: func(phase string, done, total int64) {
			if phase == "verifying" {
				phaseMu.Lock()
				sawVerifyStart = true
				if total > 0 && done >= total {
					sawVerifyFull = true
				}
				phaseMu.Unlock()
			}
		},
	}

	gotHash, err := downloadFileWithOptions(ctx, srv.Client(), srv.URL+"/large.gguf", dest, expectedHash, true, nil, opts)
	if err != nil || gotHash != expectedHash {
		t.Fatalf("work-stealing chunk download with per-segment retry failed: err=%v hash=%q", err, gotHash)
	}
	if seg1Failures.Load() < 3 {
		t.Fatalf("expected chunk #1 to fail twice and succeed on retry 3, got %d hits", seg1Failures.Load())
	}
	phaseMu.Lock()
	okStart, okFull := sawVerifyStart, sawVerifyFull
	phaseMu.Unlock()
	if !okStart || !okFull {
		t.Fatalf("expected verifying phase callbacks (start=%v full=%v)", okStart, okFull)
	}

	// Verify ListModels exposes resumable cached progress from intact .part.meta on disk.
	mgr, root := newTestManager(t, []CatalogItem{
		{
			ID:              "qwen-resumable",
			Kind:            KindModel,
			Slot:            "llm",
			Name:            "Resumable LLM",
			Version:         "v1",
			DownloadURL:     srv.URL + "/large.gguf",
			SHA256:          expectedHash,
			RequireChecksum: true,
			RelPath:         "llm/resumable/model.gguf",
		},
	}, nil)
	targetPath := filepath.Join(root, "models", "llm", "resumable", "model.gguf")
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		t.Fatalf("mkdir resumable: %v", err)
	}
	partPath := targetPath + ".part"
	metaPath := partPath + ".meta"
	if err := os.WriteFile(partPath, payload[:256*1024], 0o644); err != nil {
		t.Fatalf("write resumable part: %v", err)
	}
	meta, _ := buildInitialPartMetaWithChunk(0, int64(len(payload)), 4, 64*1024, 128*1024)
	meta.Segments[0].Written = 64 * 1024
	meta.Segments[1].Written = 64 * 1024
	if err := savePartMetaAtomic(metaPath, &meta); err != nil {
		t.Fatalf("save resumable meta: %v", err)
	}

	listResp, err := mgr.ListModels(ctx)
	if err != nil || len(listResp.Items) != 1 {
		t.Fatalf("ListModels failed: err=%v resp=%+v", err, listResp)
	}
	item := listResp.Items[0]
	if item.Status != "not_installed" || item.Download.Phase != "resumable" ||
		item.Download.BytesDownloaded != 128*1024 || item.Download.TotalBytes != int64(len(payload)) || item.Download.Percent != 25 {
		t.Fatalf("expected resumable progress 128KB/512KB (25%%), got %+v", item)
	}
}

func TestParallelDownloadClosesLeadStreamImmediatelyAfterSegmentZeroAndPreservesCheckpointAcrossMirror503(t *testing.T) {
	ctx := context.Background()
	payload := makeDeterministicNonRepeatingPayload(512 * 1024) // 8 x 64 KiB
	expectedHash := sha256Hex(payload)

	leadClosedCh := make(chan struct{}, 1)
	var leadClosedBeforeTail atomic.Bool
	var tailServed atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := r.Header.Get("Range")
		start, end, ok := parseSimpleTestRange(hdr, int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Unbounded lead request (`bytes=0-`): serve chunk 0 fast, then wait for client to cancel/close before streaming rest.
		if hdr == "bytes=0-" {
			w.Header().Set("Content-Range", formatTestContentRange(0, int64(len(payload)-1), int64(len(payload))))
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write(payload[:64*1024])
			if flusher != nil {
				flusher.Flush()
			}
			// Wait for client cancel (proves worker 0 closed/cancelled leadResp immediately instead of holding it open).
			select {
			case <-r.Context().Done():
				select {
				case leadClosedCh <- struct{}{}:
				default:
				}
			case <-time.After(3 * time.Second):
			}
			return
		}

		// Slow down the very last chunk slightly so we can verify leadResp was closed BEFORE download finishes.
		if start >= 448*1024 {
			select {
			case <-leadClosedCh:
				leadClosedBeforeTail.Store(true)
			case <-time.After(800 * time.Millisecond):
			}
			tailServed.Add(1)
		}
		chunk := payload[start : end+1]
		w.Header().Set("Content-Range", formatTestContentRange(start, end, int64(len(payload))))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "lead-close.gguf")
	opts := downloadOptions{
		parallelThreshold: 128 * 1024,
		chunkThreshold:    128 * 1024,
		largeChunkSize:    64 * 1024,
		parallelWorkers:   3,
		stallTimeout:      3 * time.Second,
		segmentRetries:    2,
		retryBaseDelay:    15 * time.Millisecond,
	}
	gotHash, err := downloadFileWithOptions(ctx, srv.Client(), srv.URL+"/file.gguf", dest, expectedHash, true, nil, opts)
	if err != nil || gotHash != expectedHash {
		t.Fatalf("parallel lead-close download failed: err=%v hash=%q", err, gotHash)
	}
	if tailServed.Load() == 0 || !leadClosedBeforeTail.Load() {
		t.Fatalf("expected unbounded lead stream to be cancelled/closed immediately after segment 0 (before tail chunk completed)")
	}

	// Verify mirror fallback preserves valid .part/.part.meta across HTTP 503 instead of restarting from 0.
	var mirror2Bytes atomic.Int64
	mirror1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := r.Header.Get("Range")
		start, end, ok := parseSimpleTestRange(hdr, int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Succeed for first half (chunks 0..3), fail with 503 on chunks >= 256 KiB.
		if start >= 256*1024 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		chunk := payload[start : end+1]
		if hdr == "bytes=0-" {
			w.Header().Set("Content-Range", formatTestContentRange(0, int64(len(payload)-1), int64(len(payload))))
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[:64*1024])
			return
		}
		w.Header().Set("Content-Range", formatTestContentRange(start, end, int64(len(payload))))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
	}))
	defer mirror1.Close()

	mirror2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := r.Header.Get("Range")
		start, end, ok := parseSimpleTestRange(hdr, int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		chunk := payload[start : end+1]
		mirror2Bytes.Add(int64(len(chunk)))
		w.Header().Set("Content-Range", formatTestContentRange(start, end, int64(len(payload))))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
	}))
	defer mirror2.Close()

	dest2 := filepath.Join(t.TempDir(), "mirror-fallback.gguf")
	item := CatalogItem{
		ID:              "qwen-mirror-503",
		MirrorURLs:      []string{mirror1.URL + "/m.gguf"},
		DownloadURL:     mirror2.URL + "/m.gguf",
		SHA256:          expectedHash,
		RequireChecksum: true,
	}
	gotHash2, err := downloadWithMirrorFallbackOpts(ctx, mirror1.Client(), item, true, dest2, nil, nil, opts)
	if err != nil || gotHash2 != expectedHash {
		t.Fatalf("downloadWithMirrorFallbackOpts failed: err=%v hash=%q", err, gotHash2)
	}
	if mirror2Bytes.Load() >= int64(len(payload)) {
		t.Fatalf("expected mirror2 to resume preserved chunks (< %d bytes), but downloaded %d bytes", len(payload), mirror2Bytes.Load())
	}
}

func TestMultiFileCompanionModelVerificationReuseAndDelete(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	primaryData := []byte("primary-sensevoice-onnx-bytes-0123456789")
	tokensData := []byte("0 <blk>\n1 你\n2 好\n")
	var primaryHits atomic.Int32
	var tokensHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/model.int8.onnx":
			primaryHits.Add(1)
			_, _ = w.Write(primaryData)
		case "/tokens.txt":
			tokensHits.Add(1)
			_, _ = w.Write(tokensData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []CatalogItem{
			{
				ID:              protocol.DefaultSTTModelID,
				Kind:            KindModel,
				Slot:            "stt",
				Name:            "SenseVoice",
				Version:         "v1",
				SizeHintMB:      1,
				DownloadURL:     srv.URL + "/model.int8.onnx",
				SHA256:          sha256Hex(primaryData),
				RequireChecksum: true,
				RelPath:         "stt/sv/model.int8.onnx",
				CompanionFiles: []CompanionFileSpec{
					{
						RelPath:         "stt/sv/tokens.txt",
						DownloadURL:     srv.URL + "/tokens.txt",
						SHA256:          sha256Hex(tokensData),
						RequireChecksum: true,
						SizeBytes:       int64(len(tokensData)),
					},
				},
			},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	// Pre-place valid primary file WITHOUT companion tokens.txt -> must NOT report ready yet.
	primaryPath := filepath.Join(root, "models", "stt", "sv", "model.int8.onnx")
	tokensPath := filepath.Join(root, "models", "stt", "sv", "tokens.txt")
	if err := os.MkdirAll(filepath.Dir(primaryPath), 0o755); err != nil {
		t.Fatalf("mkdir sv dir: %v", err)
	}
	if err := os.WriteFile(primaryPath, primaryData, 0o644); err != nil {
		t.Fatalf("write pre-existing primary: %v", err)
	}

	respBefore, err := mgr.ListModels(ctx)
	if err != nil || len(respBefore.Items) != 1 || respBefore.Items[0].Status != "not_installed" {
		t.Fatalf("expected not_installed when companion tokens.txt missing, got %+v err=%v", respBefore.Items, err)
	}

	// StartDownload must skip already-verified primary file and fetch only companion tokens.txt.
	if err := mgr.StartDownload(ctx, KindModel, protocol.DefaultSTTModelID, false); err != nil {
		t.Fatalf("start download: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, err := mgr.ListModels(ctx)
		if err != nil {
			t.Fatalf("list models: %v", err)
		}
		if cur.Items[0].Status == "ready" && !cur.Items[0].Download.Active {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	respAfter, err := mgr.ListModels(ctx)
	if err != nil || respAfter.Items[0].Status != "ready" {
		t.Fatalf("expected ready after downloading companion file, got %+v err=%v", respAfter.Items, err)
	}
	if primaryHits.Load() != 0 {
		t.Fatalf("expected pre-existing verified primary file skipped (0 HTTP hits), got %d", primaryHits.Load())
	}
	if tokensHits.Load() != 1 {
		t.Fatalf("expected exactly 1 HTTP fetch for missing tokens.txt, got %d", tokensHits.Load())
	}

	// DeleteModel must remove both primary and companion files cleanly.
	if err := mgr.DeleteModel(ctx, protocol.DefaultSTTModelID); err != nil {
		t.Fatalf("delete model: %v", err)
	}
	for _, p := range []string{primaryPath, tokensPath} {
		if _, statErr := os.Stat(p); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected %s deleted, statErr=%v", p, statErr)
		}
	}
}

func TestDeleteSTTModelTriggersBeforeModelDeleteCallback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var gotSlot, gotID string
	mgr := NewManager(Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []CatalogItem{
			{
				ID:      protocol.DefaultSTTModelID,
				Kind:    KindModel,
				Slot:    "stt",
				Name:    "SenseVoice",
				Version: "1.0.0",
				RelPath: "stt/sensevoice/model.int8.onnx",
				CompanionFiles: []CompanionFileSpec{
					{RelPath: "stt/sensevoice/tokens.txt"},
				},
			},
		},
		BeforeModelDelete: func(slot, modelID string) {
			gotSlot = slot
			gotID = modelID
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	for _, rel := range []string{"stt/sensevoice/model.int8.onnx", "stt/sensevoice/tokens.txt"} {
		p := filepath.Join(root, "models", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("onnx"), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	if err := mgr.DeleteModel(ctx, protocol.DefaultSTTModelID); err != nil {
		t.Fatalf("delete stt model: %v", err)
	}
	if gotSlot != "stt" || gotID != protocol.DefaultSTTModelID {
		t.Fatalf("expected BeforeModelDelete(stt, %s), got (%q, %q)", protocol.DefaultSTTModelID, gotSlot, gotID)
	}
}

func TestRuntimeBootstrapOrchestratesSystemProxyOnlyOnOverseasFallbackAndRedactsCreds(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	nodeZip := makeTestZipBytes(t, map[string]string{
		"node-v24/node.exe":                        "node-bin",
		"node-v24/node_modules/npm/bin/npm-cli.js": "npm-cli",
	})
	uvZip := makeTestZipBytes(t, map[string]string{"uv.exe": "uv-bin"})
	ffmpegZip := makeTestZipBytes(t, map[string]string{"ffmpeg-6.1/bin/ffmpeg.exe": "ffmpeg-bin"})
	llamaZip := makeTestZipBytes(t, map[string]string{"llama-server.exe": "llama-bin"})
	smartTurnOnnx := []byte("smart-turn-proxy-fallback-test")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node.zip":
			http.ServeContent(w, r, "node.zip", time.Now(), bytes.NewReader(nodeZip))
		case "/uv.zip":
			http.ServeContent(w, r, "uv.zip", time.Now(), bytes.NewReader(uvZip))
		case "/ffmpeg.zip":
			http.ServeContent(w, r, "ffmpeg.zip", time.Now(), bytes.NewReader(ffmpegZip))
		case "/llama.zip":
			http.ServeContent(w, r, "llama.zip", time.Now(), bytes.NewReader(llamaZip))
		case "/smart-turn.onnx":
			http.ServeContent(w, r, "smart-turn.onnx", time.Now(), bytes.NewReader(smartTurnOnnx))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var dshAttempt, pyAttempt atomic.Int32
	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, env []string, _ string, name string, args ...string) ([]byte, error) {
			if len(args) == 1 && (args[0] == "-v" || args[0] == "--version" || args[0] == "-version") {
				if strings.HasSuffix(name, "node.exe") {
					return []byte("v24.24.0"), nil
				}
				return []byte("ok 1.0"), nil
			}
			if strings.HasSuffix(name, "node.exe") {
				if dshAttempt.Add(1) == 1 {
					if sysproxy.EnvValue(env, "HTTPS_PROXY") != "" || sysproxy.EnvValue(env, "HTTP_PROXY") != "" {
						return nil, errors.New("domestic npmmirror attempt must not inject Windows system proxy")
					}
					return []byte("mirror timeout"), errors.New("exit status 1")
				}
				if sysproxy.EnvValue(env, "HTTPS_PROXY") != "http://127.0.0.1:7897" ||
					sysproxy.EnvValue(env, "HTTP_PROXY") != "http://127.0.0.1:7897" {
					return nil, errors.New("official npm fallback must inject Windows system proxy")
				}
				if np := sysproxy.EnvValue(env, "NO_PROXY"); !strings.Contains(np, "::1") || !strings.Contains(np, "10.0.0.0/8") {
					return nil, errors.New("official npm fallback must merge NO_PROXY with ProxyOverride and ::1: " + np)
				}
				dshBin := filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh.cmd")
				if err := os.MkdirAll(filepath.Dir(dshBin), 0o755); err != nil {
					return nil, err
				}
				return []byte("installed dsh"), os.WriteFile(dshBin, []byte("dsh"), 0o755)
			}
			if strings.HasSuffix(name, "uv.exe") && len(args) >= 2 && args[0] == "python" {
				n := pyAttempt.Add(1)
				if n <= 2 {
					if sysproxy.EnvValue(env, "HTTPS_PROXY") != "" || sysproxy.EnvValue(env, "HTTP_PROXY") != "" {
						return nil, errors.New("domestic uv mirror attempt must not inject Windows system proxy")
					}
					return []byte("mirror error"), errors.New("exit status 1")
				}
				if sysproxy.EnvValue(env, "HTTPS_PROXY") != "http://127.0.0.1:7897" ||
					sysproxy.EnvValue(env, "HTTP_PROXY") != "http://127.0.0.1:7897" {
					return nil, errors.New("official uv fallback must inject Windows system proxy")
				}
				pyBin := filepath.Join(rtDir, "python", "cpython-3.12", "python.exe")
				if err := os.MkdirAll(filepath.Dir(pyBin), 0o755); err != nil {
					return nil, err
				}
				return []byte("installed python"), os.WriteFile(pyBin, []byte("py"), 0o755)
			}
			return nil, errors.New("unexpected command")
		},
	}

	mgr := NewManager(Config{
		BaseDir:          root,
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		DefaultModelsDir: filepath.Join(root, "models"),
		CommandRunner:    runner,
		SystemProxyLookup: func() sysproxy.Config {
			return sysproxy.Config{
				Enabled:  true,
				Server:   "127.0.0.1:7897",
				Override: "localhost;10.0.0.0/8;*.corp.local;<local>",
			}
		},
		RuntimeCatalog: []CatalogItem{
			{ID: protocol.RuntimeIDNode, Kind: KindRuntime, Name: "Node", Version: "v24.24.0", DownloadURL: srv.URL + "/node.zip", SHA256: sha256Hex(nodeZip), RequireChecksum: true, RelPath: "_downloads/node.zip", ExtractSubdir: "node", StripTopFolder: true, VerifyRelBin: "node/node.exe"},
			{ID: protocol.RuntimeIDUV, Kind: KindRuntime, Name: "uv", Version: "0.13.16", DownloadURL: srv.URL + "/uv.zip", SHA256: sha256Hex(uvZip), RequireChecksum: true, RelPath: "_downloads/uv.zip", ExtractSubdir: "uv", VerifyRelBin: "uv/uv.exe"},
			{ID: protocol.RuntimeIDFFmpeg, Kind: KindRuntime, Name: "FFmpeg", Version: "b6.1.1", DownloadURL: srv.URL + "/ffmpeg.zip", SHA256: sha256Hex(ffmpegZip), RequireChecksum: true, RelPath: "_downloads/ffmpeg.zip", ExtractSubdir: "bin", StripTopFolder: true, ExtractOnlyPrefix: "bin/", VerifyRelBin: "bin/ffmpeg.exe"},
			{ID: protocol.RuntimeIDLlama, Kind: KindRuntime, Name: "llama.cpp", Version: "b13385", DownloadURL: srv.URL + "/llama.zip", SHA256: sha256Hex(llamaZip), RequireChecksum: true, RelPath: "_downloads/llama.zip", ExtractSubdir: "llama", VerifyRelBin: "llama/llama-server.exe"},
			{ID: protocol.RuntimeIDSmartTurn, Kind: KindRuntime, Name: "Smart Turn", Version: "v3.2-cpu", DownloadURL: srv.URL + "/smart-turn.onnx", SHA256: sha256Hex(smartTurnOnnx), RequireChecksum: true, RelPath: protocol.SmartTurnModelRelPath, VerifyRelBin: protocol.SmartTurnModelRelPath},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if err := mgr.StartRuntimeBootstrap(true); err != nil {
		t.Fatalf("StartRuntimeBootstrap(true) failed: %v", err)
	}
	status := waitBootstrapDone(t, mgr)
	if status.Error != "" {
		t.Fatalf("expected bootstrap to succeed, got err=%q steps=%+v", status.Error, status.Steps)
	}
	for _, step := range status.Steps {
		if step.ID == protocol.RuntimeIDVoiceSttEnv || step.ID == protocol.RuntimeIDVoiceTtsEnv {
			if step.Status != "skipped" {
				t.Fatalf("expected %s skipped when sidecars/voice is absent, got %+v", step.ID, step)
			}
			continue
		}
		if step.Status != "done" {
			t.Fatalf("expected bootstrap step %s done, got %+v", step.ID, step)
		}
	}
	if dshAttempt.Load() != 2 || pyAttempt.Load() != 3 {
		t.Fatalf("expected dshAttempt=2 pyAttempt=3, got dsh=%d py=%d", dshAttempt.Load(), pyAttempt.Load())
	}

	// Verify downloadWithMirrorFallback with credentialed failing proxy redacts password via sanitizeErrorString.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedAddr := closedSrv.Listener.Addr().String()
	closedSrv.Close()

	mirrorFailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "mirror unavailable", http.StatusServiceUnavailable)
	}))
	defer mirrorFailSrv.Close()

	credClient := newDownloadHTTPClient(
		func(string) string { return "" },
		func() sysproxy.Config {
			return sysproxy.Config{
				Enabled: true,
				Server:  "http://alice:s3cr3tProxyPass@" + closedAddr,
			}
		},
	)
	_, dlErr := downloadWithMirrorFallback(
		context.Background(),
		credClient,
		CatalogItem{
			ID:              "cred-redact-check",
			DownloadURL:     "https://downloads.example.invalid/llama.zip",
			MirrorURLs:      []string{mirrorFailSrv.URL + "/mirror-fail"},
			SHA256:          sha256Hex(llamaZip),
			RequireChecksum: true,
		},
		true,
		filepath.Join(root, "out.zip"),
		nil,
		nil,
	)
	if dlErr == nil {
		t.Fatalf("expected download error through closed proxy")
	}
	sanitized := sanitizeErrorString(dlErr.Error())
	if strings.Contains(sanitized, "s3cr3tProxyPass") {
		t.Fatalf("sanitized download error leaked proxy password: %q", sanitized)
	}
}

func TestDefaultCatalogHas17BTTSAnd16KLocalLLMAndPreferredSlotSelection(t *testing.T) {
	catalog := DefaultModelCatalog()
	byID := make(map[string]CatalogItem, len(catalog))
	for _, item := range catalog {
		byID[item.ID] = item
	}

	tts17B, ok := byID[protocol.DefaultTTSModel17BID]
	if !ok {
		t.Fatalf("DefaultModelCatalog missing %s", protocol.DefaultTTSModel17BID)
	}
	if tts17B.Slot != "tts" || tts17B.ModelType != localTTSModelTypeBase || !tts17B.RequireChecksum || len(tts17B.SHA256) != 64 || len(tts17B.CompanionFiles) < 6 {
		t.Fatalf("unexpected 1.7B TTS catalog item: %+v", tts17B)
	}
	for _, cvID := range []string{protocol.DefaultTTSModel06BCustomVoiceID, protocol.DefaultTTSModel17BCustomVoiceID} {
		cv, exists := byID[cvID]
		if !exists || cv.Slot != "tts" || cv.ModelType != localTTSModelTypeCustomVoice || len(cv.Speakers) == 0 || cv.Speakers[0] != "serena" {
			t.Fatalf("expected builtin custom_voice catalog item %s with default serena speaker, got exists=%v item=%+v", cvID, exists, cv)
		}
		if cv.CompanionFiles[0].RelPath == "" || cv.CompanionFiles[0].SizeBytes != 4908 {
			t.Fatalf("expected %s config.json SizeBytes=4908, got %+v", cvID, cv.CompanionFiles[0])
		}
	}
	for _, llmID := range []string{"qwen3.5-4b-q4km", "qwen3.5-9b-q4km"} {
		llm, exists := byID[llmID]
		if !exists || llm.ContextWindow != 16384 {
			t.Fatalf("expected %s ContextWindow=16384 for 16GB VRAM coexistence, got exists=%v cw=%d", llmID, exists, llm.ContextWindow)
		}
	}

	// Verify FindReadyModelForSlot honors preferredModelID across multiple ready local TTS models.
	mgr, root := newTestManager(t, []CatalogItem{
		{ID: protocol.DefaultTTSModelID, Kind: KindModel, Slot: "tts", Name: "0.6B", Version: "v1", RelPath: "tts/06b/model.safetensors"},
		{ID: protocol.DefaultTTSModel17BID, Kind: KindModel, Slot: "tts", Name: "1.7B", Version: "v1", RelPath: "tts/17b/model.safetensors"},
	}, nil)
	for _, rel := range []string{"tts/06b/model.safetensors", "tts/17b/model.safetensors"} {
		p := filepath.Join(root, "models", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("weights"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	p17, ok17, err := mgr.FindReadyModelForSlot(ctx, "tts", protocol.DefaultTTSModel17BID)
	if err != nil || !ok17 || !strings.HasSuffix(filepath.ToSlash(p17), "tts/17b/model.safetensors") {
		t.Fatalf("expected 1.7B selected when preferred, got path=%q ok=%v err=%v", p17, ok17, err)
	}
	p06, ok06, err := mgr.FindReadyModelForSlot(ctx, "tts", protocol.DefaultTTSModelID)
	if err != nil || !ok06 || !strings.HasSuffix(filepath.ToSlash(p06), "tts/06b/model.safetensors") {
		t.Fatalf("expected 0.6B selected when preferred, got path=%q ok=%v err=%v", p06, ok06, err)
	}
}

func TestBootstrapDSHRepairInvokesBeforeDSHRepairHookBeforeRemoval(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Pre-populate all runtimes as healthy EXCEPT corrupted DSH (fails version probe), so StartRuntimeBootstrap repairs DSH via public API.
	for rel, body := range map[string]string{
		"node/node.exe":                                  "node-bin",
		"node/node_modules/npm/bin/npm-cli.js":           "npm-cli",
		"uv/uv.exe":                                      "uv-bin",
		"python/cpython-3.12/python.exe":                 "py-bin",
		"bin/ffmpeg.exe":                                 "ffmpeg-bin",
		"llama/llama-server.exe":                         "llama-bin",
		"dsh/node_modules/@deepseek-ai/dsh/package.json": `{"bin":{"dsh":"lib/bin.js"}}`,
		"dsh/node_modules/@deepseek-ai/dsh/lib/bin.js":   "broken-dsh",
	} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stPayload := []byte("smart-turn-stub-payload")
	stPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(stPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stPath, stPayload, 0o644); err != nil {
		t.Fatal(err)
	}

	var hookCalledBeforeRemoval atomic.Bool
	dshDir := filepath.Join(rtDir, "dsh")
	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, _ []string, _ string, name string, args ...string) ([]byte, error) {
			if len(args) == 1 && (args[0] == "-v" || args[0] == "--version" || args[0] == "-version") {
				if strings.HasSuffix(name, "node.exe") {
					return []byte("v24.24.0"), nil
				}
				return []byte("1.0.0"), nil
			}
			if len(args) == 2 && strings.HasSuffix(filepath.ToSlash(args[0]), "lib/bin.js") && args[1] == "--version" {
				return []byte("broken"), errors.New("exit status 1")
			}
			if strings.HasSuffix(name, "node.exe") && len(args) > 0 && strings.HasSuffix(filepath.ToSlash(args[0]), "npm-cli.js") {
				repairedEntry := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "lib", "bin.js")
				if err := os.MkdirAll(filepath.Dir(repairedEntry), 0o755); err != nil {
					return nil, err
				}
				_ = os.WriteFile(filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "package.json"), []byte(`{"bin":{"dsh":"lib/bin.js"}}`), 0o644)
				return []byte("reinstalled"), os.WriteFile(repairedEntry, []byte("ok"), 0o755)
			}
			return nil, errors.New("unexpected command")
		},
	}

	mgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        rtDir,
		DSHHome:           dshHome,
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		BeforeDSHRepair: func() {
			if _, statErr := os.Stat(dshDir); statErr == nil {
				hookCalledBeforeRemoval.Store(true)
			}
		},
		AfterDSHBootstrap: func(context.Context, bool, func(int, string)) error {
			return nil
		},
		RuntimeCatalog: []CatalogItem{
			{ID: protocol.RuntimeIDSmartTurn, Kind: KindRuntime, Name: "Smart Turn", Version: "v3.2-cpu", SHA256: sha256Hex(stPayload), RequireChecksum: true, RelPath: protocol.SmartTurnModelRelPath, VerifyRelBin: protocol.SmartTurnModelRelPath},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if err := mgr.StartRuntimeBootstrap(true); err != nil {
		t.Fatalf("StartRuntimeBootstrap(true) failed: %v", err)
	}
	status := waitBootstrapDone(t, mgr)
	if status.Error != "" {
		t.Fatalf("expected bootstrap DSH repair to succeed, got err=%q steps=%+v", status.Error, status.Steps)
	}
	if !hookCalledBeforeRemoval.Load() {
		t.Fatalf("expected BeforeDSHRepair hook to run before removing corrupted .runtime/dsh directory")
	}
}

func TestLocalCustomVoiceAutoScanSecurityAndSlotPriority(t *testing.T) {
	ctx := context.Background()
	mgr, root := newTestManager(t, []CatalogItem{
		{ID: protocol.DefaultTTSModelID, Kind: KindModel, Slot: "tts", Name: "0.6B Base", Version: "v1", RelPath: "tts/qwen3-tts-0.6b-base/model.safetensors"},
	}, nil)

	modelsDir := filepath.Join(root, "models")
	// 1. Seed a ready catalog base TTS model so we can test slot fallback priority.
	basePath := filepath.Join(modelsDir, "tts", "qwen3-tts-0.6b-base", "model.safetensors")
	if err := os.MkdirAll(filepath.Dir(basePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(basePath, []byte("base-weights"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Seed a valid local fine-tuned custom_voice model with explicit model-meta.json (recommended=true, hardwareTag, defaultSpeaker).
	cvDir := filepath.Join(modelsDir, "tts", "muxiaokui-v6-2slot-pro")
	if err := os.MkdirAll(filepath.Join(cvDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "model.safetensors"), []byte("cv-weights"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "speech_tokenizer", "model.safetensors"), []byte("tok-weights"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"tts_model_size": "1b7",
		"talker_config": {"spk_id": {"muxiaokui_lively": 3001, "muxiaokui_calm": 3000}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "model-meta.json"), []byte(`{
		"name": "沐小葵 · v6 双情感专属音色",
		"description": "1.7B 微调双情感槽",
		"recommended": true,
		"hardwareTag": "ROCm / CUDA (1.7B)",
		"defaultSpeaker": "muxiaokui_lively"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2b. Seed a second local custom_voice model WITHOUT model-meta.json to verify safe defaults (ReadOnly=true, Recommended=false, neutral HardwareTag).
	cvPlainDir := filepath.Join(modelsDir, "tts", "plain-custom")
	if err := os.MkdirAll(filepath.Join(cvPlainDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(cvPlainDir, "model.safetensors"), []byte("plain-w"), 0o644)
	_ = os.WriteFile(filepath.Join(cvPlainDir, "speech_tokenizer", "model.safetensors"), []byte("plain-t"), 0o644)
	_ = os.WriteFile(filepath.Join(cvPlainDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"talker_config": {"spk_id": {"speaker_b": 3001, "speaker_a": 3000}}
	}`), 0o644)

	// 3. Seed a local Base (zero-shot clone) model folder: discovered as an external base model without built-in speakers.
	baseDir := filepath.Join(modelsDir, "tts", "custom-base-only")
	if err := os.MkdirAll(filepath.Join(baseDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(baseDir, "model.safetensors"), []byte("w"), 0o644)
	_ = os.WriteFile(filepath.Join(baseDir, "speech_tokenizer", "model.safetensors"), []byte("t"), 0o644)
	_ = os.WriteFile(filepath.Join(baseDir, "config.json"), []byte(`{"tts_model_type":"base","tts_model_size":"1b7"}`), 0o644)

	// 3b. Seed invalid directories that must be silently ignored: missing speech_tokenizer, empty spk_id, unsupported model type.
	missingTokDir := filepath.Join(modelsDir, "tts", "broken-no-tok")
	if err := os.MkdirAll(missingTokDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(missingTokDir, "model.safetensors"), []byte("w"), 0o644)
	_ = os.WriteFile(filepath.Join(missingTokDir, "config.json"), []byte(`{"tts_model_type":"custom_voice","talker_config":{"spk_id":{"a":1}}}`), 0o644)

	emptySpkDir := filepath.Join(modelsDir, "tts", "broken-empty-speakers")
	if err := os.MkdirAll(filepath.Join(emptySpkDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(emptySpkDir, "model.safetensors"), []byte("w"), 0o644)
	_ = os.WriteFile(filepath.Join(emptySpkDir, "speech_tokenizer", "model.safetensors"), []byte("t"), 0o644)
	_ = os.WriteFile(filepath.Join(emptySpkDir, "config.json"), []byte(`{"tts_model_type":"custom_voice","talker_config":{"spk_id":{}}}`), 0o644)

	unsupportedDir := filepath.Join(modelsDir, "tts", "voice-design-only")
	if err := os.MkdirAll(filepath.Join(unsupportedDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(unsupportedDir, "model.safetensors"), []byte("w"), 0o644)
	_ = os.WriteFile(filepath.Join(unsupportedDir, "speech_tokenizer", "model.safetensors"), []byte("t"), 0o644)
	_ = os.WriteFile(filepath.Join(unsupportedDir, "config.json"), []byte(`{"tts_model_type":"voice_design"}`), 0o644)

	nonIntSpkDir := filepath.Join(modelsDir, "tts", "broken-nonint-speakers")
	if err := os.MkdirAll(filepath.Join(nonIntSpkDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(nonIntSpkDir, "model.safetensors"), []byte("w"), 0o644)
	_ = os.WriteFile(filepath.Join(nonIntSpkDir, "speech_tokenizer", "model.safetensors"), []byte("t"), 0o644)
	_ = os.WriteFile(filepath.Join(nonIntSpkDir, "config.json"), []byte(`{"tts_model_type":"custom_voice","talker_config":{"spk_id":{"loud":"yes","flag":true}}}`), 0o644)

	resp, err := mgr.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(resp.Items) != 4 {
		t.Fatalf("expected 1 catalog + 2 custom_voice + 1 base external models, got %d: %+v", len(resp.Items), resp.Items)
	}

	byID := make(map[string]protocol.ModelView, len(resp.Items))
	for _, it := range resp.Items {
		byID[it.ID] = it
	}
	cvView, ok := byID["local-tts-muxiaokui-v6-2slot-pro"]
	if !ok {
		t.Fatalf("expected local-tts-muxiaokui-v6-2slot-pro discovered, got %+v", resp.Items)
	}
	if cvView.Slot != "tts" || cvView.Status != "ready" || cvView.ModelType != "custom_voice" || !cvView.Recommended || !cvView.ReadOnly {
		t.Fatalf("unexpected custom_voice view fields: %+v", cvView)
	}
	if cvView.Name != "沐小葵 · v6 双情感专属音色" || cvView.Description != "1.7B 微调双情感槽" || cvView.HardwareTag != "ROCm / CUDA (1.7B)" {
		t.Fatalf("expected model-meta.json fields applied, got %+v", cvView)
	}
	// defaultSpeaker="muxiaokui_lively" must be placed first.
	wantMetaSpeakers := []string{"muxiaokui_lively", "muxiaokui_calm"}
	if !reflect.DeepEqual(cvView.Speakers, wantMetaSpeakers) {
		t.Fatalf("expected defaultSpeaker-first speakers %v, got %v", wantMetaSpeakers, cvView.Speakers)
	}

	plainView, ok := byID["local-tts-plain-custom"]
	if !ok {
		t.Fatalf("expected local-tts-plain-custom discovered, got %+v", resp.Items)
	}
	if !plainView.ReadOnly || plainView.Recommended || plainView.HardwareTag != "本地微调" {
		t.Fatalf("expected plain custom_voice ReadOnly=true Recommended=false HardwareTag=本地微调, got %+v", plainView)
	}
	wantPlainSpeakers := []string{"speaker_a", "speaker_b"}
	if !reflect.DeepEqual(plainView.Speakers, wantPlainSpeakers) {
		t.Fatalf("expected sorted speakers %v, got %v", wantPlainSpeakers, plainView.Speakers)
	}

	extBaseView, ok := byID["local-tts-custom-base-only"]
	if !ok {
		t.Fatalf("expected local-tts-custom-base-only discovered, got %+v", resp.Items)
	}
	if extBaseView.Slot != "tts" || extBaseView.Status != "ready" || extBaseView.ModelType != "base" || !extBaseView.ReadOnly || extBaseView.Recommended {
		t.Fatalf("unexpected external base view fields: %+v", extBaseView)
	}
	if len(extBaseView.Speakers) != 0 || extBaseView.HardwareTag != "本地导入" || extBaseView.Version != "base-1b7" {
		t.Fatalf("expected external base model without speakers and 本地导入 tag, got %+v", extBaseView)
	}

	// Verify SetModelsDir isolates the local custom_voice cache cleanly.
	emptyModelsDir := t.TempDir()
	if _, err := mgr.SetModelsDir(ctx, emptyModelsDir); err != nil {
		t.Fatalf("SetModelsDir empty dir: %v", err)
	}
	emptyResp, err := mgr.ListModels(ctx)
	if err != nil || len(emptyResp.Items) != 1 {
		t.Fatalf("expected zero local custom_voice after switching to empty modelsDir, got %+v err=%v", emptyResp.Items, err)
	}
	if _, err := mgr.SetModelsDir(ctx, modelsDir); err != nil {
		t.Fatalf("SetModelsDir back to modelsDir: %v", err)
	}

	// FindReadyModelForSlot honors exact preferredModelID when available...
	exactPath, ok, err := mgr.FindReadyModelForSlot(ctx, "tts", protocol.DefaultTTSModelID)
	if err != nil || !ok || exactPath != basePath {
		t.Fatalf("expected exact preferred base model %q, got %q ok=%v err=%v", basePath, exactPath, ok, err)
	}
	// ...and prefers custom_voice over base when preferredModelID is empty or unavailable.
	fallbackPath, ok, err := mgr.FindReadyModelForSlot(ctx, "tts", "non-existent-id")
	if err != nil || !ok || fallbackPath != filepath.Join(cvDir, "model.safetensors") {
		t.Fatalf("expected custom_voice preferred fallback, got %q ok=%v err=%v", fallbackPath, ok, err)
	}
}

func TestRuntimeBootstrapParallelBranchesAndOnRuntimeChanged(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	nodeZip := makeTestZipBytes(t, map[string]string{
		"node-v24/node.exe":                        "node-bin",
		"node-v24/node_modules/npm/bin/npm-cli.js": "npm-cli",
	})
	uvZip := makeTestZipBytes(t, map[string]string{"uv.exe": "uv-bin"})
	ffmpegZip := makeTestZipBytes(t, map[string]string{"ffmpeg/bin/ffmpeg.exe": "ffmpeg-bin"})
	llamaZip := makeTestZipBytes(t, map[string]string{"llama-server.exe": "llama-bin"})
	smartTurnOnnx := []byte("smart-turn-parallel-payload")

	var activeDL, peakDL atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := activeDL.Add(1)
		for {
			prev := peakDL.Load()
			if cur <= prev || peakDL.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer activeDL.Add(-1)
		time.Sleep(120 * time.Millisecond)

		switch r.URL.Path {
		case "/node.zip":
			http.ServeContent(w, r, "node.zip", time.Now(), bytes.NewReader(nodeZip))
		case "/uv.zip":
			http.ServeContent(w, r, "uv.zip", time.Now(), bytes.NewReader(uvZip))
		case "/ffmpeg.zip":
			http.ServeContent(w, r, "ffmpeg.zip", time.Now(), bytes.NewReader(ffmpegZip))
		case "/llama.zip":
			http.ServeContent(w, r, "llama.zip", time.Now(), bytes.NewReader(llamaZip))
		case "/smart-turn.onnx":
			http.ServeContent(w, r, "smart-turn.onnx", time.Now(), bytes.NewReader(smartTurnOnnx))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var runtimeChangedHits atomic.Int32
	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, _ []string, _ string, name string, args ...string) ([]byte, error) {
			if strings.HasSuffix(name, "node.exe") {
				dshBin := filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh.cmd")
				if err := os.MkdirAll(filepath.Dir(dshBin), 0o755); err != nil {
					return nil, err
				}
				return []byte("ok"), os.WriteFile(dshBin, []byte("dsh"), 0o755)
			}
			if strings.HasSuffix(name, "uv.exe") && len(args) >= 2 && args[0] == "python" {
				pyBin := filepath.Join(rtDir, "python", "cpython-3.12", "python.exe")
				if err := os.MkdirAll(filepath.Dir(pyBin), 0o755); err != nil {
					return nil, err
				}
				return []byte("ok"), os.WriteFile(pyBin, []byte("py"), 0o755)
			}
			return []byte("v24.24.0"), nil
		},
	}

	mgr := NewManager(Config{
		BaseDir:           root,
		RuntimeDir:        rtDir,
		DSHHome:           dshHome,
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		OnRuntimeChanged: func() {
			runtimeChangedHits.Add(1)
		},
		RuntimeCatalog: []CatalogItem{
			{ID: protocol.RuntimeIDNode, Kind: KindRuntime, Name: "Node", Version: "v24.24.0", DownloadURL: srv.URL + "/node.zip", SHA256: sha256Hex(nodeZip), RequireChecksum: true, RelPath: "_downloads/node.zip", ExtractSubdir: "node", StripTopFolder: true, VerifyRelBin: "node/node.exe"},
			{ID: protocol.RuntimeIDUV, Kind: KindRuntime, Name: "uv", Version: "0.13.16", DownloadURL: srv.URL + "/uv.zip", SHA256: sha256Hex(uvZip), RequireChecksum: true, RelPath: "_downloads/uv.zip", ExtractSubdir: "uv", VerifyRelBin: "uv/uv.exe"},
			{ID: protocol.RuntimeIDFFmpeg, Kind: KindRuntime, Name: "FFmpeg", Version: "b6.1.1", DownloadURL: srv.URL + "/ffmpeg.zip", SHA256: sha256Hex(ffmpegZip), RequireChecksum: true, RelPath: "_downloads/ffmpeg.zip", ExtractSubdir: "bin", StripTopFolder: true, ExtractOnlyPrefix: "bin/", VerifyRelBin: "bin/ffmpeg.exe"},
			{ID: protocol.RuntimeIDLlama, Kind: KindRuntime, Name: "llama.cpp", Version: "b13385", DownloadURL: srv.URL + "/llama.zip", SHA256: sha256Hex(llamaZip), RequireChecksum: true, RelPath: "_downloads/llama.zip", ExtractSubdir: "llama", VerifyRelBin: "llama/llama-server.exe"},
			{ID: protocol.RuntimeIDSmartTurn, Kind: KindRuntime, Name: "Smart Turn", Version: "v3.2-cpu", DownloadURL: srv.URL + "/smart-turn.onnx", SHA256: sha256Hex(smartTurnOnnx), RequireChecksum: true, RelPath: protocol.SmartTurnModelRelPath, VerifyRelBin: protocol.SmartTurnModelRelPath},
		},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)

	if err := mgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("StartRuntimeBootstrap: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled {
		t.Fatalf("expected parallel bootstrap success, got %+v", res)
	}
	if peak := peakDL.Load(); peak < 3 {
		t.Fatalf("expected parallel runtime downloads across independent branches (peak >= 3), got %d", peak)
	}
	hitsAfterBootstrap := runtimeChangedHits.Load()
	if hitsAfterBootstrap < 1 {
		t.Fatalf("expected OnRuntimeChanged called after bootstrap (DSH ready + completion), got %d", hitsAfterBootstrap)
	}

	// Single runtime download must also trigger OnRuntimeChanged upon completion.
	if err := mgr.StartDownload(context.Background(), KindRuntime, protocol.RuntimeIDUV, false); err != nil {
		t.Fatalf("StartDownload runtime-uv: %v", err)
	}
	prog := waitDownloadDone(t, mgr, KindRuntime, protocol.RuntimeIDUV)
	if prog.Error != "" {
		t.Fatalf("single runtime download failed: %+v", prog)
	}
	if runtimeChangedHits.Load() != hitsAfterBootstrap+1 {
		t.Fatalf("expected OnRuntimeChanged incremented by 1 after single runtime download (got %d, want %d)", runtimeChangedHits.Load(), hitsAfterBootstrap+1)
	}

	// Verify that when one independent chain fails (e.g., FFmpeg checksum mismatch), sibling chains keep
	// running untouched instead of being cancelled (chains are isolated) and the failure error is preserved.
	failRoot := t.TempDir()
	failRT := filepath.Join(failRoot, ".runtime")
	failDSHHome := filepath.Join(failRoot, ".dsh-home")
	failStore, err := store.Open(filepath.Join(failRoot, "data", "app.db"))
	if err != nil {
		t.Fatalf("open fail store: %v", err)
	}
	t.Cleanup(func() { _ = failStore.Close() })

	// Pre-place node so [Node -> DSH] advances straight into blocking DSH install while FFmpeg fails checksum.
	for _, rel := range []string{"node/node.exe", "node/node_modules/npm/bin/npm-cli.js", "uv/uv.exe", "python/cpython-3.12/python.exe", "llama/llama-server.exe"} {
		p := filepath.Join(failRT, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("ok"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stFailPath := filepath.Join(failRT, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(stFailPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stFailPath, smartTurnOnnx, 0o644); err != nil {
		t.Fatal(err)
	}

	dshBlocking := make(chan struct{}, 1)
	var dshSawCancel atomic.Bool
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Wait briefly for DSH branch to enter blocking wait, then return corrupted bytes for FFmpeg.
		select {
		case <-dshBlocking:
		case <-time.After(1 * time.Second):
		}
		_, _ = w.Write([]byte("corrupted-ffmpeg-payload"))
	}))
	defer failSrv.Close()

	failRunner := &stubBootstrapRunner{
		fn: func(ctx context.Context, _ []string, _ string, _ string, args ...string) ([]byte, error) {
			if len(args) == 1 && (args[0] == "-v" || args[0] == "--version" || args[0] == "-version") {
				if args[0] == "-v" {
					return []byte("v24.24.0"), nil
				}
				return []byte("1.0.0"), nil
			}
			select {
			case dshBlocking <- struct{}{}:
			default:
			}
			<-ctx.Done()
			dshSawCancel.Store(true)
			return nil, ctx.Err()
		},
	}

	failMgr := NewManager(Config{
		BaseDir:           failRoot,
		RuntimeDir:        failRT,
		DSHHome:           failDSHHome,
		DefaultModelsDir:  filepath.Join(failRoot, "models"),
		CommandRunner:     failRunner,
		SystemProxyLookup: disabledSystemProxy,
		RuntimeCatalog: []CatalogItem{
			{ID: protocol.RuntimeIDFFmpeg, Kind: KindRuntime, Name: "FFmpeg", Version: "b6.1.1", DownloadURL: failSrv.URL + "/bad-ffmpeg.zip", SHA256: sha256Hex(ffmpegZip), RequireChecksum: true, RelPath: "_downloads/ffmpeg.zip", ExtractSubdir: "bin", VerifyRelBin: "bin/ffmpeg.exe"},
			{ID: protocol.RuntimeIDSmartTurn, Kind: KindRuntime, Name: "Smart Turn", Version: "v3.2-cpu", SHA256: sha256Hex(smartTurnOnnx), RelPath: protocol.SmartTurnModelRelPath, VerifyRelBin: protocol.SmartTurnModelRelPath},
		},
	}, failStore, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(failMgr.Shutdown)

	if err := failMgr.StartRuntimeBootstrap(false); err != nil {
		t.Fatalf("StartRuntimeBootstrap fail-isolation test: %v", err)
	}
	failDeadline := time.Now().Add(3 * time.Second)
	for {
		st := failMgr.BootstrapStatus()
		if st.Steps[4].Status == "failed" {
			break
		}
		if time.Now().After(failDeadline) {
			t.Fatalf("timed out waiting for FFmpeg checksum failure, got %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if dshSawCancel.Load() {
		t.Fatalf("expected sibling DSH chain to keep running untouched when FFmpeg chain fails")
	}
	if !failMgr.CancelRuntimeBootstrap() {
		t.Fatalf("expected active DSH chain to be cancellable after FFmpeg chain failed")
	}
	failRes := waitBootstrapDone(t, failMgr)
	if failRes.Error == "" || !strings.Contains(failRes.Error, "checksum") {
		t.Fatalf("expected checksum failure preserved, got %+v", failRes)
	}
	if failRes.Steps[4].Status != "failed" || failRes.Steps[1].Status != "cancelled" {
		t.Fatalf("expected FFmpeg step failed and DSH step cancelled after explicit cancel, got %+v", failRes.Steps)
	}
}

func TestVoicePlanCoversAllGPUVendors(t *testing.T) {
	cases := []struct {
		name            string
		gpu             *protocol.GPUInfo
		wantProfile     string
		wantTorchSpec   string
		wantMirrorSub   string
		wantOfficialSub string
		wantEstimateMB  int64
		wantTargetMB    int64
	}{
		{
			name:            "NVIDIA RTX 5090 Blackwell selects cu128",
			gpu:             &protocol.GPUInfo{Name: "NVIDIA GeForce RTX 5090", Vendor: "NVIDIA", VRAMGB: 32, IsDiscrete: true},
			wantProfile:     "cuda-cu128",
			wantTorchSpec:   "torch==2.9.1+cu128",
			wantMirrorSub:   "mirrors.nju.edu.cn/pytorch/whl/cu128",
			wantOfficialSub: "download.pytorch.org/whl/cu128",
			wantEstimateMB:  4200,
			wantTargetMB:    10000,
		},
		{
			name:            "NVIDIA RTX 4070 selects cu126",
			gpu:             &protocol.GPUInfo{Name: "NVIDIA GeForce RTX 4070", Vendor: "NVIDIA", VRAMGB: 12, IsDiscrete: true},
			wantProfile:     "cuda-cu126",
			wantTorchSpec:   "torch==2.9.1+cu126",
			wantMirrorSub:   "mirrors.nju.edu.cn/pytorch/whl/cu126",
			wantOfficialSub: "download.pytorch.org/whl/cu126",
			wantEstimateMB:  4200,
			wantTargetMB:    10000,
		},
		{
			name:            "AMD RX 9070 XT RDNA4 selects gfx120X ROCm",
			gpu:             &protocol.GPUInfo{Name: "AMD Radeon RX 9070 XT", Vendor: "AMD", VRAMGB: 16, IsDiscrete: true},
			wantProfile:     "rocm-gfx120x",
			wantTorchSpec:   "torch==2.9.1+rocm7.13.0",
			wantMirrorSub:   "repo.amd.com/rocm/whl/gfx120X-all",
			wantOfficialSub: "repo.amd.com/rocm/whl/gfx120X-all",
			wantEstimateMB:  5600,
			wantTargetMB:    15000,
		},
		{
			name:            "AMD RX 7900 XTX RDNA3 selects gfx110X ROCm",
			gpu:             &protocol.GPUInfo{Name: "AMD Radeon RX 7900 XTX", Vendor: "AMD", VRAMGB: 24, IsDiscrete: true},
			wantProfile:     "rocm-gfx110x",
			wantTorchSpec:   "torch==2.9.1+rocm7.13.0",
			wantMirrorSub:   "repo.amd.com/rocm/whl/gfx110X-all",
			wantOfficialSub: "repo.amd.com/rocm/whl/gfx110X-all",
			wantEstimateMB:  5600,
			wantTargetMB:    15000,
		},
		{
			name:            "Older AMD RX 6700 XT falls back to CPU",
			gpu:             &protocol.GPUInfo{Name: "AMD Radeon RX 6700 XT", Vendor: "AMD", VRAMGB: 12, IsDiscrete: true},
			wantProfile:     "cpu",
			wantTorchSpec:   "torch==2.9.1+cpu",
			wantMirrorSub:   "mirrors.nju.edu.cn/pytorch/whl/cpu",
			wantOfficialSub: "download.pytorch.org/whl/cpu",
			wantEstimateMB:  1300,
			wantTargetMB:    2600,
		},
		{
			name:            "Intel Arc or Sandbox no GPU falls back to CPU",
			gpu:             nil,
			wantProfile:     "cpu",
			wantTorchSpec:   "torch==2.9.1+cpu",
			wantMirrorSub:   "mirrors.nju.edu.cn/pytorch/whl/cpu",
			wantOfficialSub: "download.pytorch.org/whl/cpu",
			wantEstimateMB:  1300,
			wantTargetMB:    2600,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := voiceplan.Select(tc.gpu)
			if plan.Profile != tc.wantProfile || plan.TorchSpec != tc.wantTorchSpec {
				t.Fatalf("unexpected plan: got profile=%q torch=%q, want profile=%q torch=%q", plan.Profile, plan.TorchSpec, tc.wantProfile, tc.wantTorchSpec)
			}
			if !strings.Contains(plan.MirrorIndexURL, tc.wantMirrorSub) {
				t.Fatalf("expected MirrorIndexURL containing %q, got %q", tc.wantMirrorSub, plan.MirrorIndexURL)
			}
			if !strings.Contains(plan.OfficialIndexURL, tc.wantOfficialSub) {
				t.Fatalf("expected OfficialIndexURL containing %q, got %q", tc.wantOfficialSub, plan.OfficialIndexURL)
			}
			if plan.EstimateInstallMB != tc.wantEstimateMB || plan.ProgressTargetMB != tc.wantTargetMB {
				t.Fatalf("unexpected size hints: got estimate=%d target=%d, want %d/%d", plan.EstimateInstallMB, plan.ProgressTargetMB, tc.wantEstimateMB, tc.wantTargetMB)
			}
			if plan.Label == "" || plan.TorchaudioSpec == "" || plan.ProxyProbeHost == "" {
				t.Fatalf("plan missing label/torchaudio/proxy probe host: %+v", plan)
			}
		})
	}
}

func writeVoiceRequirementsStub(t *testing.T, sidecarDir string) {
	t.Helper()
	if err := os.MkdirAll(sidecarDir, 0o755); err != nil {
		t.Fatalf("mkdir sidecar: %v", err)
	}
	files := map[string]string{
		"server.py":             "# stub\n",
		"requirements-base.txt": "fastapi==0.115.0\n",
		"requirements-stt.txt":  "sherpa-onnx==2.0.4\n",
		"requirements-tts.txt":  "faster-qwen3-tts==0.5.4\ntransformers==5.15.1\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(sidecarDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

func fakeCreateVenv(t *testing.T, venvDir string) error {
	t.Helper()
	venvPy := filepath.Join(venvDir, "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(venvPy), 0o755); err != nil {
		return err
	}
	return os.WriteFile(venvPy, []byte("venv-py"), 0o755)
}

func newScopedManager(t *testing.T, root string, runner CommandRunner, mutate func(*Config)) *Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := Config{
		BaseDir:           root,
		RuntimeDir:        filepath.Join(root, ".runtime"),
		DSHHome:           filepath.Join(root, ".dsh-home"),
		DefaultModelsDir:  filepath.Join(root, "models"),
		CommandRunner:     runner,
		SystemProxyLookup: disabledSystemProxy,
		RuntimeCatalog:    []CatalogItem{},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	mgr := NewManager(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(mgr.Shutdown)
	return mgr
}

func TestStartRuntimeBootstrapWithScopeVoiceSttInstallsLightweightEnv(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	sidecarDir := filepath.Join(root, "sidecars", "voice")
	writeVoiceRequirementsStub(t, sidecarDir)

	var venvCalls, pipCalls atomic.Int32
	var progressSeen atomic.Bool
	var mu sync.Mutex
	var venvArgs, pipArgs []string
	var mgr *Manager
	runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
		switch {
		case len(args) > 0 && args[0] == "venv":
			venvCalls.Add(1)
			mu.Lock()
			venvArgs = append([]string(nil), args...)
			mu.Unlock()
			if err := fakeCreateVenv(t, args[len(args)-1]); err != nil {
				return nil, err
			}
			return []byte("created venv"), nil
		case len(args) > 0 && args[0] == "pip":
			pipCalls.Add(1)
			mu.Lock()
			pipArgs = append([]string(nil), args...)
			mu.Unlock()
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				status := mgr.BootstrapStatus()
				if idx := runtimeStepIndex(protocol.RuntimeIDVoiceSttEnv); idx >= 0 && idx < len(status.Steps) && strings.Contains(status.Steps[idx].Detail, "可中断后续传") {
					progressSeen.Store(true)
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			return []byte("installed stt"), nil
		case len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx"):
			return []byte("sherpa-onnx ready\n"), nil
		}
		return []byte("ok"), nil
	})
	mgr = newScopedManager(t, root, runner, func(cfg *Config) {
		cfg.VoiceEnvProgressInterval = 10 * time.Millisecond
		// GPU presence must not influence the CPU-only STT environment.
		cfg.DetectPrimaryGPU = func(context.Context) *protocol.GPUInfo {
			return &protocol.GPUInfo{Name: "NVIDIA GeForce RTX 5080", Vendor: "NVIDIA", VRAMGB: 16, IsDiscrete: true}
		}
	})

	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeVoiceStt); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(voice-stt) failed: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled || res.Scope != protocol.BootstrapScopeVoiceStt {
		t.Fatalf("expected clean voice-stt bootstrap, got %+v", res)
	}
	wantStatuses := map[int]string{0: "pending", 1: "pending", 2: "skipped", 3: "skipped", 4: "pending", 5: "pending", 6: "pending", 7: "done", 8: "pending"}
	for idx, want := range wantStatuses {
		if res.Steps[idx].Status != want {
			t.Fatalf("step %d (%s): got %q want %q (%+v)", idx, res.Steps[idx].ID, res.Steps[idx].Status, want, res.Steps[idx])
		}
	}
	if !strings.Contains(res.Steps[7].Detail, "CPU 轻量版") || !strings.Contains(res.Steps[7].Detail, "sherpa-onnx ready") {
		t.Fatalf("expected STT done detail with CPU lightweight label and version, got %+v", res.Steps[7])
	}
	if venvCalls.Load() != 1 || pipCalls.Load() != 1 {
		t.Fatalf("expected 1 venv + 1 pip call for STT env, got venv=%d pip=%d", venvCalls.Load(), pipCalls.Load())
	}
	if !progressSeen.Load() {
		t.Fatal("expected voice env install to wire progress monitor updates while pip is running")
	}
	mu.Lock()
	vArgs := append([]string(nil), venvArgs...)
	pArgs := append([]string(nil), pipArgs...)
	mu.Unlock()
	if len(vArgs) == 0 || vArgs[0] != "venv" || vArgs[len(vArgs)-1] != filepath.Join(rtDir, "voice-venvs", ".venv-stt") {
		t.Fatalf("expected venv created at .runtime/voice-venvs/.venv-stt, got %v", vArgs)
	}
	for _, a := range vArgs {
		if a == "--clear" {
			t.Fatalf("voice env install must never pass --clear: %v", vArgs)
		}
	}
	joinedPip := strings.Join(pArgs, " ")
	for _, want := range []string{"-r", filepath.Join(sidecarDir, "requirements-base.txt"), filepath.Join(sidecarDir, "requirements-stt.txt"), "pypi.tuna.tsinghua.edu.cn"} {
		if !strings.Contains(joinedPip, want) {
			t.Fatalf("expected STT pip args containing %q, got %s", want, joinedPip)
		}
	}
	for _, banned := range []string{"requirements-tts.txt", "torch", "--extra-index-url", "transformers"} {
		if strings.Contains(joinedPip, banned) {
			t.Fatalf("STT pip args must not contain %q, got %s", banned, joinedPip)
		}
	}
	if _, err := os.Stat(filepath.Join(rtDir, "voice-venvs", ".venv-stt", "Scripts", "python.exe")); err != nil {
		t.Fatalf("expected isolated .venv-stt python to exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sidecarDir, ".venv-stt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected legacy sidecarDir/.venv-stt not to be created, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(rtDir, "voice-venvs", ".venv-tts")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected .venv-tts not to be created by voice-stt scope, err=%v", err)
	}
}

func TestStartRuntimeBootstrapWithScopeVoiceTtsInstallsHardwareMatchedEnv(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	sidecarDir := filepath.Join(root, "sidecars", "voice")
	writeVoiceRequirementsStub(t, sidecarDir)

	var venvCalls, pipCalls atomic.Int32
	var mu sync.Mutex
	var venvArgs, pipArgs []string
	runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
		switch {
		case len(args) > 0 && args[0] == "venv":
			venvCalls.Add(1)
			mu.Lock()
			venvArgs = append([]string(nil), args...)
			mu.Unlock()
			if err := fakeCreateVenv(t, args[len(args)-1]); err != nil {
				return nil, err
			}
			return []byte("created venv"), nil
		case len(args) > 0 && args[0] == "pip":
			pipCalls.Add(1)
			mu.Lock()
			pipArgs = append([]string(nil), args...)
			mu.Unlock()
			return []byte("installed tts"), nil
		case len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "faster_qwen3_tts"):
			return []byte("torch 2.9.1+rocm7.13.0 (rocm)\n"), nil
		}
		return []byte("ok"), nil
	})
	mgr := newScopedManager(t, root, runner, func(cfg *Config) {
		cfg.DetectPrimaryGPU = func(context.Context) *protocol.GPUInfo {
			return &protocol.GPUInfo{Name: "AMD Radeon RX 9070 XT", Vendor: "AMD", VRAMGB: 16, IsDiscrete: true}
		}
	})

	if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceTts); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(voice-tts) failed: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled || res.Scope != protocol.BootstrapScopeVoiceTts {
		t.Fatalf("expected clean voice-tts bootstrap, got %+v", res)
	}
	wantStatuses := map[int]string{0: "pending", 1: "pending", 2: "skipped", 3: "skipped", 4: "pending", 5: "pending", 6: "pending", 7: "pending", 8: "done"}
	for idx, want := range wantStatuses {
		if res.Steps[idx].Status != want {
			t.Fatalf("step %d (%s): got %q want %q (%+v)", idx, res.Steps[idx].ID, res.Steps[idx].Status, want, res.Steps[idx])
		}
	}
	detail := res.Steps[8].Detail
	if !strings.Contains(detail, "AMD Windows ROCm (RDNA4)") || !strings.Contains(detail, "torch 2.9.1+rocm7.13.0 (rocm)") {
		t.Fatalf("expected TTS done detail with ROCm label and torch version, got %q", detail)
	}
	if venvCalls.Load() != 1 || pipCalls.Load() != 1 {
		t.Fatalf("expected 1 venv + 1 pip call for TTS env, got venv=%d pip=%d", venvCalls.Load(), pipCalls.Load())
	}
	mu.Lock()
	vArgs := append([]string(nil), venvArgs...)
	pArgs := append([]string(nil), pipArgs...)
	mu.Unlock()
	if len(vArgs) == 0 || vArgs[len(vArgs)-1] != filepath.Join(rtDir, "voice-venvs", ".venv-tts") {
		t.Fatalf("expected venv created at .runtime/voice-venvs/.venv-tts, got %v", vArgs)
	}
	for _, a := range vArgs {
		if a == "--clear" {
			t.Fatalf("voice env install must never pass --clear: %v", vArgs)
		}
	}
	joinedPip := strings.Join(pArgs, " ")
	for _, want := range []string{
		filepath.Join(sidecarDir, "requirements-base.txt"),
		filepath.Join(sidecarDir, "requirements-tts.txt"),
		"torch==2.9.1+rocm7.13.0",
		"torchaudio==2.9.0+rocm7.13.0",
		"--extra-index-url https://repo.amd.com/rocm/whl/gfx120X-all/",
		"--index-url https://pypi.org/simple",
	} {
		if !strings.Contains(joinedPip, want) {
			t.Fatalf("expected TTS pip args containing %q, got %s", want, joinedPip)
		}
	}
	if strings.Contains(joinedPip, "requirements-stt.txt") {
		t.Fatalf("TTS pip args must not include STT requirements: %s", joinedPip)
	}
	if _, err := os.Stat(filepath.Join(rtDir, "voice-venvs", ".venv-tts", "Scripts", "python.exe")); err != nil {
		t.Fatalf("expected isolated .venv-tts python to exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sidecarDir, ".venv-tts")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected legacy sidecarDir/.venv-tts not to be created, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(rtDir, "voice-venvs", ".venv-stt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected .venv-stt not to be created by voice-tts scope, err=%v", err)
	}
}

func TestRuntimeBootstrapInstallsIsolatedVoiceEnvWithHardwarePlan(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	sidecarDir := filepath.Join(root, "app", "sidecars", "voice")
	writeVoiceRequirementsStub(t, sidecarDir)
	seedReadyRuntimeStubs(t, rtDir)
	dshEntry := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "bin", "dsh.js")
	if err := os.MkdirAll(filepath.Dir(dshEntry), 0o755); err != nil {
		t.Fatalf("mkdir dsh: %v", err)
	}
	if err := os.WriteFile(dshEntry, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write dsh entry: %v", err)
	}

	var beforeRepairCalled atomic.Bool
	var torchMirrorFailed atomic.Bool
	var sawOfficialTorchWithBase atomic.Bool
	var sawSTTLightweight atomic.Bool
	var sawVerifyImport atomic.Bool

	runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case len(args) > 0 && args[0] == "venv":
			if err := fakeCreateVenv(t, args[len(args)-1]); err != nil {
				return nil, err
			}
			return []byte("created venv"), nil
		case len(args) > 0 && args[0] == "pip" && strings.Contains(joined, "requirements-stt.txt"):
			if strings.Contains(joined, "torch") || strings.Contains(joined, "requirements-tts.txt") {
				return nil, errors.New("STT pip must stay torch-free")
			}
			sawSTTLightweight.Store(true)
			return []byte("installed stt"), nil
		case len(args) > 0 && args[0] == "pip" && strings.Contains(joined, "torch==2.9.1+cu128") && strings.Contains(joined, "mirrors.nju.edu.cn"):
			torchMirrorFailed.Store(true)
			return []byte("mirror 503"), errors.New("exit status 1")
		case len(args) > 0 && args[0] == "pip" && strings.Contains(joined, "torch==2.9.1+cu128") && strings.Contains(joined, "download.pytorch.org/whl/cu128") && strings.Contains(joined, "requirements-base.txt") && strings.Contains(joined, "requirements-tts.txt"):
			sawOfficialTorchWithBase.Store(true)
			return []byte("installed cu128+base+tts"), nil
		case len(args) >= 2 && args[0] == "-c":
			if strings.Contains(args[1], "sherpa_onnx") {
				return []byte("sherpa-onnx ready\n"), nil
			}
			if strings.Contains(args[1], "faster_qwen3_tts") {
				sawVerifyImport.Store(true)
				return []byte("torch 2.9.1+cu128 (cuda)\n"), nil
			}
		}
		return []byte("ok"), nil
	})

	mgr := newScopedManager(t, root, runner, func(cfg *Config) {
		cfg.CheckDSHProfileReady = func() bool { return true }
		cfg.RuntimeCatalog = []CatalogItem{
			{ID: protocol.RuntimeIDSmartTurn, Kind: KindRuntime, Name: "Smart Turn", Version: "v3.2-cpu", RelPath: protocol.SmartTurnModelRelPath, VerifyRelBin: protocol.SmartTurnModelRelPath},
		}
		cfg.BeforeVoiceEnvRepair = func() { beforeRepairCalled.Store(true) }
		cfg.DetectPrimaryGPU = func(context.Context) *protocol.GPUInfo {
			return &protocol.GPUInfo{Name: "NVIDIA GeForce RTX 5080", Vendor: "NVIDIA", VRAMGB: 16, IsDiscrete: true}
		}
	})

	if err := mgr.StartRuntimeBootstrap(true); err != nil {
		t.Fatalf("StartRuntimeBootstrap(true) failed: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled || len(res.Steps) != 9 {
		t.Fatalf("expected clean 9-step bootstrap via public API, got %+v", res)
	}
	if !beforeRepairCalled.Load() {
		t.Fatal("expected BeforeVoiceEnvRepair callback invoked")
	}
	if !torchMirrorFailed.Load() || !sawOfficialTorchWithBase.Load() {
		t.Fatalf("expected cu128 mirror attempt then official fallback with base+tts requirements, mirrorFailed=%v official=%v", torchMirrorFailed.Load(), sawOfficialTorchWithBase.Load())
	}
	if !sawSTTLightweight.Load() {
		t.Fatal("expected lightweight STT pip install without torch")
	}
	if !sawVerifyImport.Load() {
		t.Fatal("expected post-install TTS python import verification")
	}
	if res.Steps[7].Status != "done" || !strings.Contains(res.Steps[7].Detail, "sherpa-onnx ready") {
		t.Fatalf("expected step 7 STT env done with lightweight version, got %+v", res.Steps[7])
	}
	if res.Steps[8].Status != "done" || !strings.Contains(res.Steps[8].Detail, "2.9.1+cu128") {
		t.Fatalf("expected step 8 TTS env done with torch version, got %+v", res.Steps[8])
	}
}

func TestStartRuntimeBootstrapWithScopeChatSkipsVoiceAndNotifiesOnDSH(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	sidecarDir := filepath.Join(root, "sidecars", "voice")
	writeVoiceRequirementsStub(t, sidecarDir)

	// Pre-populate ONLY chat-group binaries (Node + DSH + llama); leave all voice-group items missing!
	seedReadyRuntimeStubs(t, rtDir)
	dshEntry := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "bin", "dsh.js")
	if err := os.MkdirAll(filepath.Dir(dshEntry), 0o755); err != nil {
		t.Fatalf("mkdir dsh: %v", err)
	}
	if err := os.WriteFile(dshEntry, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write dsh entry: %v", err)
	}

	var voiceCmdInvoked atomic.Bool
	var runtimeChangedCalls atomic.Int32
	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, _ []string, _ string, name string, args ...string) ([]byte, error) {
			joined := strings.ToLower(name + " " + strings.Join(args, " "))
			if strings.Contains(joined, "uv") || strings.Contains(joined, "python") || strings.Contains(joined, "ffmpeg") || strings.Contains(joined, "torch") || strings.Contains(joined, "venv") {
				voiceCmdInvoked.Store(true)
				return nil, errors.New("voice command must NOT run in scope=chat")
			}
			if strings.HasSuffix(strings.ToLower(name), "node.exe") && len(args) == 1 && args[0] == "-v" {
				return []byte("v24.24.0\n"), nil
			}
			return []byte("ok\n"), nil
		},
	}

	mgr := newScopedManager(t, root, runner, func(cfg *Config) {
		cfg.CheckDSHProfileReady = func() bool { return false }
		cfg.OnRuntimeChanged = func() { runtimeChangedCalls.Add(1) }
	})

	if err := mgr.StartRuntimeBootstrapWithScope(true, "bogus"); !errors.Is(err, ErrInvalidBootstrapScope) {
		t.Fatalf("expected ErrInvalidBootstrapScope for bogus scope, got %v", err)
	}

	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeChat); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(chat) failed: %v", err)
	}
	// Untouched non-target components stay pending in chat scope (no pre-marked skipped steps anymore).
	immediate := mgr.BootstrapStatus()
	for _, voiceIdx := range []int{2, 3, 4, 6, 7, 8} {
		if immediate.Steps[voiceIdx].Status != "pending" {
			t.Fatalf("expected voice step %d to stay pending in chat scope, got %+v", voiceIdx, immediate.Steps[voiceIdx])
		}
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled || res.Scope != protocol.BootstrapScopeChat {
		t.Fatalf("expected clean chat-scoped bootstrap, got %+v", res)
	}
	if voiceCmdInvoked.Load() {
		t.Fatal("scope=chat must never invoke uv/python/ffmpeg/torch voice commands")
	}
	for _, voiceIdx := range []int{2, 3, 4, 6, 7, 8} {
		if res.Steps[voiceIdx].Status != "pending" {
			t.Fatalf("expected voice step %d (%s) pending in chat scope, got %+v", voiceIdx, res.Steps[voiceIdx].ID, res.Steps[voiceIdx])
		}
	}
	if res.Steps[0].Status != "skipped" || res.Steps[1].Status != "done" || res.Steps[5].Status != "skipped" {
		t.Fatalf("expected node/llama skipped and dsh done, got node=%s dsh=%s llama=%s",
			res.Steps[0].Status, res.Steps[1].Status, res.Steps[5].Status)
	}
	if got := runtimeChangedCalls.Load(); got != 2 {
		t.Fatalf("expected OnRuntimeChanged called exactly twice (once for DSH done + once at completion, skipping already-ready steps), got %d", got)
	}
}

func TestStartRuntimeBootstrapWithScopeVoiceSkipsChat(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	sidecarDir := filepath.Join(root, "sidecars", "voice")
	writeVoiceRequirementsStub(t, sidecarDir)

	// Pre-populate ONLY shared voice runtime binaries; leave Node/DSH/llama completely absent!
	uvBin := filepath.Join(rtDir, "uv", "uv.exe")
	pyBin := filepath.Join(rtDir, "python", "cpython-3.12.16-windows-x86_64-none", "python.exe")
	ffmpegBin := filepath.Join(rtDir, "bin", "ffmpeg.exe")
	smartTurnFile := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	for _, p := range []string{uvBin, pyBin, ffmpegBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(smartTurnFile), 0o755); err != nil {
		t.Fatalf("mkdir smartturn: %v", err)
	}
	// Exact size match triggers SmartTurn skip without network download.
	f, err := os.Create(smartTurnFile)
	if err != nil {
		t.Fatalf("create smartturn: %v", err)
	}
	if err := f.Truncate(protocol.SmartTurnModelSizeBytes); err != nil {
		_ = f.Close()
		t.Fatalf("truncate smartturn: %v", err)
	}
	_ = f.Close()

	var chatCmdInvoked atomic.Bool
	var mu sync.Mutex
	var createdVenvs, pipCommands []string
	runner := stubVersionRunner(func(_ context.Context, name string, args []string) ([]byte, error) {
		joined := strings.ToLower(name + " " + strings.Join(args, " "))
		if strings.Contains(joined, "node") || strings.Contains(joined, "dsh") || strings.Contains(joined, "llama") {
			chatCmdInvoked.Store(true)
			return nil, errors.New("chat command must NOT run in scope=voice")
		}
		switch {
		case len(args) > 0 && args[0] == "venv":
			venvDir := args[len(args)-1]
			mu.Lock()
			createdVenvs = append(createdVenvs, filepath.Base(venvDir))
			mu.Unlock()
			if err := fakeCreateVenv(t, venvDir); err != nil {
				return nil, err
			}
			return []byte("created venv"), nil
		case len(args) > 0 && args[0] == "pip":
			mu.Lock()
			pipCommands = append(pipCommands, strings.Join(args, " "))
			mu.Unlock()
			return []byte("installed"), nil
		case len(args) >= 2 && args[0] == "-c":
			if strings.Contains(args[1], "sherpa_onnx") {
				return []byte("sherpa-onnx ready\n"), nil
			}
			if strings.Contains(args[1], "faster_qwen3_tts") {
				return []byte("torch 2.9.1+cpu (cpu)\n"), nil
			}
		}
		return []byte("ok"), nil
	})

	mgr := newScopedManager(t, root, runner, func(cfg *Config) {
		cfg.RuntimeCatalog = []CatalogItem{
			{ID: protocol.RuntimeIDSmartTurn, Kind: KindRuntime, Name: "Smart Turn", Version: "v3.2-cpu", RelPath: protocol.SmartTurnModelRelPath, VerifyRelBin: protocol.SmartTurnModelRelPath},
		}
	})

	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeVoice); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(voice) failed: %v", err)
	}
	immediate := mgr.BootstrapStatus()
	for _, chatIdx := range []int{0, 1, 5} {
		if immediate.Steps[chatIdx].Status != "pending" {
			t.Fatalf("expected chat step %d to stay pending in voice scope, got %+v", chatIdx, immediate.Steps[chatIdx])
		}
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled || res.Scope != protocol.BootstrapScopeVoice {
		t.Fatalf("expected clean voice-scoped bootstrap, got %+v", res)
	}
	if chatCmdInvoked.Load() {
		t.Fatal("scope=voice must never invoke node/dsh/llama chat commands")
	}
	for _, chatIdx := range []int{0, 1, 5} {
		if res.Steps[chatIdx].Status != "pending" {
			t.Fatalf("expected chat step %d pending in voice scope, got %+v", chatIdx, res.Steps[chatIdx])
		}
	}
	if res.Steps[4].Status != "skipped" || res.Steps[6].Status != "skipped" {
		t.Fatalf("expected ffmpeg and smart-turn skipped in voice scope, got %+v / %+v", res.Steps[4], res.Steps[6])
	}
	if res.Steps[7].Status != "done" || res.Steps[8].Status != "done" {
		t.Fatalf("expected both role-specific voice envs installed under scope=voice, got %+v / %+v", res.Steps[7], res.Steps[8])
	}
	mu.Lock()
	venvs := append([]string(nil), createdVenvs...)
	pips := append([]string(nil), pipCommands...)
	mu.Unlock()
	if len(venvs) != 2 || !reflect.DeepEqual(sortedStrings(venvs), []string{".venv-stt", ".venv-tts"}) {
		t.Fatalf("expected .venv-stt and .venv-tts created, got %v", venvs)
	}
	sawSTT, sawTTS := false, false
	for _, cmd := range pips {
		if strings.Contains(cmd, "requirements-stt.txt") && !strings.Contains(cmd, "torch") && strings.Contains(cmd, "requirements-base.txt") {
			sawSTT = true
		}
		if strings.Contains(cmd, "requirements-tts.txt") && strings.Contains(cmd, "torch==2.9.1+cpu") && strings.Contains(cmd, "requirements-base.txt") {
			sawTTS = true
		}
	}
	if !sawSTT || !sawTTS {
		t.Fatalf("expected lightweight STT pip and torch TTS pip commands, got %v", pips)
	}
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func TestVoiceEnvInstallResumesWithExistingVenv(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	sidecarDir := filepath.Join(root, "sidecars", "voice")
	writeVoiceRequirementsStub(t, sidecarDir)
	isolatedVenvDir := filepath.Join(rtDir, "voice-venvs", ".venv-stt")
	venvPy := filepath.Join(isolatedVenvDir, "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(venvPy), 0o755); err != nil {
		t.Fatalf("mkdir venv: %v", err)
	}
	if err := os.WriteFile(venvPy, []byte("venv-py"), 0o755); err != nil {
		t.Fatalf("write venv python: %v", err)
	}
	keepFile := filepath.Join(isolatedVenvDir, "keep.txt")
	if err := os.WriteFile(keepFile, []byte("partial install"), 0o644); err != nil {
		t.Fatalf("write keep marker: %v", err)
	}

	var profProbes, venvCalls, pipCalls, beforeRepair atomic.Int32
	runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
		switch {
		case len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx"):
			if profProbes.Add(1) == 1 {
				return nil, errors.New("module not found: sherpa_onnx")
			}
			return []byte("sherpa-onnx ready\n"), nil
		case len(args) >= 2 && args[0] == "-c" && args[1] == "print('ok')":
			return []byte("ok\n"), nil
		case len(args) > 0 && args[0] == "venv":
			venvCalls.Add(1)
			return nil, errors.New("venv must be reused instead of recreated")
		case len(args) > 0 && args[0] == "pip":
			pipCalls.Add(1)
			return []byte("installed stt"), nil
		}
		return []byte("ok"), nil
	})
	mgr := newScopedManager(t, root, runner, func(cfg *Config) {
		cfg.BeforeVoiceEnvRepair = func() { beforeRepair.Add(1) }
	})

	if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceStt); err != nil {
		t.Fatalf("start voice-stt bootstrap: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Steps[7].Status != "done" {
		t.Fatalf("expected STT env install to resume and finish, got %+v", res)
	}
	if venvCalls.Load() != 0 {
		t.Fatalf("expected existing healthy venv to be reused without uv venv --clear, got %d venv calls", venvCalls.Load())
	}
	if pipCalls.Load() != 1 || beforeRepair.Load() != 1 {
		t.Fatalf("expected 1 pip install after repair hook, got pip=%d beforeRepair=%d", pipCalls.Load(), beforeRepair.Load())
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("expected existing .venv-stt content preserved for resumable install: %v", err)
	}
}

func TestVoiceEnvInstallRecreatesBrokenVenv(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	sidecarDir := filepath.Join(root, "sidecars", "voice")
	writeVoiceRequirementsStub(t, sidecarDir)
	isolatedVenvDir := filepath.Join(rtDir, "voice-venvs", ".venv-stt")
	venvPy := filepath.Join(isolatedVenvDir, "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(venvPy), 0o755); err != nil {
		t.Fatalf("mkdir venv: %v", err)
	}
	if err := os.WriteFile(venvPy, []byte("broken-py"), 0o755); err != nil {
		t.Fatalf("write broken venv python: %v", err)
	}
	staleFile := filepath.Join(isolatedVenvDir, "stale.txt")
	if err := os.WriteFile(staleFile, []byte("stale"), 0o644); err != nil {
		t.Fatalf("write stale file: %v", err)
	}

	var profProbes, venvCalls, staleGone atomic.Bool
	var profProbeCount atomic.Int32
	runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
		switch {
		case len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx"):
			if profProbeCount.Add(1) == 1 {
				return nil, errors.New("module not found: sherpa_onnx")
			}
			return []byte("sherpa-onnx ready\n"), nil
		case len(args) >= 2 && args[0] == "-c" && args[1] == "print('ok')":
			profProbes.Store(true)
			return nil, errors.New("broken interpreter")
		case len(args) > 0 && args[0] == "venv":
			venvCalls.Store(true)
			venvDir := args[len(args)-1]
			if _, err := os.Stat(staleFile); errors.Is(err, os.ErrNotExist) {
				staleGone.Store(true)
			}
			for _, a := range args {
				if a == "--clear" {
					return nil, errors.New("venv must not pass --clear")
				}
			}
			if err := fakeCreateVenv(t, venvDir); err != nil {
				return nil, err
			}
			return []byte("created venv"), nil
		case len(args) > 0 && args[0] == "pip":
			return []byte("installed stt"), nil
		}
		return []byte("ok"), nil
	})
	mgr := newScopedManager(t, root, runner, nil)

	if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceStt); err != nil {
		t.Fatalf("start voice-stt bootstrap: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Steps[7].Status != "done" {
		t.Fatalf("expected broken venv to be recreated and installed, got %+v", res)
	}
	if !profProbes.Load() || !venvCalls.Load() || !staleGone.Load() {
		t.Fatalf("expected handshake failure then clean venv recreation, handshake=%v venv=%v staleGone=%v", profProbes.Load(), venvCalls.Load(), staleGone.Load())
	}
}

func TestVoiceEnvInstallReusesHealthyLegacyAndMigratesBrokenLegacy(t *testing.T) {
	t.Run("healthy legacy app/sidecars/voice venv is skipped without reinstall", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		seedReadyRuntimeStubs(t, rtDir)
		sidecarDir := filepath.Join(root, "app", "sidecars", "voice")
		writeVoiceRequirementsStub(t, sidecarDir)
		legacyPy := filepath.Join(sidecarDir, ".venv-stt", "Scripts", "python.exe")
		if err := os.MkdirAll(filepath.Dir(legacyPy), 0o755); err != nil {
			t.Fatalf("mkdir legacy venv: %v", err)
		}
		if err := os.WriteFile(legacyPy, []byte("healthy-legacy"), 0o755); err != nil {
			t.Fatalf("write legacy python: %v", err)
		}

		var venvCalls, pipCalls atomic.Int32
		runner := stubVersionRunner(func(_ context.Context, name string, args []string) ([]byte, error) {
			if len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx") && name == legacyPy {
				return []byte("sherpa-onnx ready\n"), nil
			}
			if len(args) > 0 && args[0] == "venv" {
				venvCalls.Add(1)
			}
			if len(args) > 0 && args[0] == "pip" {
				pipCalls.Add(1)
			}
			return []byte("ok"), nil
		})
		mgr := newScopedManager(t, root, runner, nil)
		if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceStt); err != nil {
			t.Fatalf("start voice-stt bootstrap: %v", err)
		}
		res := waitBootstrapDone(t, mgr)
		if res.Error != "" || res.Steps[7].Status != "skipped" {
			t.Fatalf("expected healthy legacy venv skipped without reinstall, got %+v", res.Steps[7])
		}
		if venvCalls.Load() != 0 || pipCalls.Load() != 0 {
			t.Fatalf("healthy legacy venv must not trigger venv/pip install, got venv=%d pip=%d", venvCalls.Load(), pipCalls.Load())
		}
	})

	t.Run("broken legacy app/sidecars/voice venv rebuilds into .runtime/voice-venvs and cleans legacy debris", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		seedReadyRuntimeStubs(t, rtDir)
		sidecarDir := filepath.Join(root, "app", "sidecars", "voice")
		writeVoiceRequirementsStub(t, sidecarDir)
		legacyDir := filepath.Join(sidecarDir, ".venv-stt")
		legacyPy := filepath.Join(legacyDir, "Scripts", "python.exe")
		if err := os.MkdirAll(filepath.Dir(legacyPy), 0o755); err != nil {
			t.Fatalf("mkdir legacy venv: %v", err)
		}
		if err := os.WriteFile(legacyPy, []byte("broken-legacy"), 0o755); err != nil {
			t.Fatalf("write legacy python: %v", err)
		}

		wantIsolatedDir := filepath.Join(rtDir, "voice-venvs", ".venv-stt")
		wantIsolatedPy := filepath.Join(wantIsolatedDir, "Scripts", "python.exe")
		runner := stubVersionRunner(func(_ context.Context, name string, args []string) ([]byte, error) {
			switch {
			case len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx"):
				if name == legacyPy {
					return nil, errors.New("corrupted legacy venv")
				}
				if name == wantIsolatedPy {
					return []byte("sherpa-onnx ready\n"), nil
				}
				return nil, errors.New("unexpected python probe target")
			case len(args) > 0 && args[0] == "venv":
				if args[len(args)-1] != wantIsolatedDir {
					return nil, fmt.Errorf("expected isolated target %s, got %s", wantIsolatedDir, args[len(args)-1])
				}
				if err := fakeCreateVenv(t, wantIsolatedDir); err != nil {
					return nil, err
				}
				return []byte("created isolated venv"), nil
			case len(args) > 0 && args[0] == "pip":
				return []byte("installed stt"), nil
			}
			return []byte("ok"), nil
		})
		mgr := newScopedManager(t, root, runner, nil)
		if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceStt); err != nil {
			t.Fatalf("start voice-stt bootstrap: %v", err)
		}
		res := waitBootstrapDone(t, mgr)
		if res.Error != "" || res.Steps[7].Status != "done" {
			t.Fatalf("expected broken legacy venv rebuilt into isolated dir, got %+v", res.Steps[7])
		}
		if _, err := os.Stat(wantIsolatedPy); err != nil {
			t.Fatalf("expected new isolated venv python at %s: %v", wantIsolatedPy, err)
		}
		if _, err := os.Stat(legacyDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected broken legacy venv %s removed after isolated rebuild, err=%v", legacyDir, err)
		}
	})

	t.Run("resuming isolated install still cleans stale legacy venv debris missing python.exe", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		seedReadyRuntimeStubs(t, rtDir)
		sidecarDir := filepath.Join(root, "app", "sidecars", "voice")
		writeVoiceRequirementsStub(t, sidecarDir)

		// Legacy dir has leftover site-packages debris without Scripts/python.exe.
		legacyDir := filepath.Join(sidecarDir, ".venv-stt")
		legacyDebris := filepath.Join(legacyDir, "Lib", "site-packages", "debris.bin")
		if err := os.MkdirAll(filepath.Dir(legacyDebris), 0o755); err != nil {
			t.Fatalf("mkdir legacy debris: %v", err)
		}
		if err := os.WriteFile(legacyDebris, []byte("leftover"), 0o644); err != nil {
			t.Fatalf("write legacy debris: %v", err)
		}

		// Isolated dir already has a half-installed venv from an interrupted prior run.
		isolatedDir := filepath.Join(rtDir, "voice-venvs", ".venv-stt")
		isolatedPy := filepath.Join(isolatedDir, "Scripts", "python.exe")
		if err := os.MkdirAll(filepath.Dir(isolatedPy), 0o755); err != nil {
			t.Fatalf("mkdir isolated venv: %v", err)
		}
		if err := os.WriteFile(isolatedPy, []byte("partial-isolated"), 0o755); err != nil {
			t.Fatalf("write isolated python: %v", err)
		}

		var probeCalls atomic.Int32
		runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
			switch {
			case len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx"):
				if probeCalls.Add(1) == 1 {
					return nil, errors.New("incomplete isolated install")
				}
				return []byte("sherpa-onnx ready\n"), nil
			case len(args) >= 2 && args[0] == "-c" && args[1] == "print('ok')":
				return []byte("ok\n"), nil
			case len(args) > 0 && args[0] == "pip":
				return []byte("resumed stt"), nil
			}
			return []byte("ok"), nil
		})
		mgr := newScopedManager(t, root, runner, nil)
		if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceStt); err != nil {
			t.Fatalf("start voice-stt bootstrap: %v", err)
		}
		res := waitBootstrapDone(t, mgr)
		if res.Error != "" || res.Steps[7].Status != "done" {
			t.Fatalf("expected resumed isolated install to succeed, got %+v", res.Steps[7])
		}
		if _, err := os.Stat(legacyDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected stale legacy debris %s cleaned after resumed isolated install, err=%v", legacyDir, err)
		}
	})
}

func TestVoiceEnvProgressMonitorReportsWrittenBytes(t *testing.T) {
	dir := t.TempDir()
	blobPath := filepath.Join(dir, "blob.bin")
	f, err := os.Create(blobPath)
	if err != nil {
		t.Fatalf("create blob: %v", err)
	}
	if err := f.Truncate(150 * 1024 * 1024); err != nil {
		_ = f.Close()
		t.Fatalf("truncate blob: %v", err)
	}
	_ = f.Close()
	cacheDir := t.TempDir()

	type progressSample struct {
		pct    int
		detail string
	}
	updates := make(chan progressSample, 4)
	stop := make(chan struct{})
	done := make(chan struct{})
	go monitorVoiceEnvProgress(context.Background(), voiceSttProfile(), dir, cacheDir, 0, 300*1024*1024, 10*time.Millisecond, stop, done, func(pct int, detail string) {
		select {
		case updates <- progressSample{pct: pct, detail: detail}:
		default:
		}
	})

	var updated progressSample
	select {
	case updated = <-updates:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for progress monitor update")
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("progress monitor did not stop")
	}
	if updated.pct < 54 || updated.pct > 56 {
		t.Fatalf("expected progress ~55%% for 150MB of 300MB target, got %+v", updated)
	}
	for _, want := range []string{"已写入 150 MB", "预计约 280 MB", "可中断后续传"} {
		if !strings.Contains(updated.detail, want) {
			t.Fatalf("expected progress detail containing %q, got %q", want, updated.detail)
		}
	}
}

func TestVoiceEnvProgressIgnoresPreExistingSharedCache(t *testing.T) {
	venvDir := t.TempDir()
	venvBlob := filepath.Join(venvDir, "blob.bin")
	f, err := os.Create(venvBlob)
	if err != nil {
		t.Fatalf("create venv blob: %v", err)
	}
	if err := f.Truncate(150 * 1024 * 1024); err != nil {
		_ = f.Close()
		t.Fatalf("truncate venv blob: %v", err)
	}
	_ = f.Close()
	cacheDir := t.TempDir()
	cacheBlob := filepath.Join(cacheDir, "preexisting.bin")
	cf, err := os.Create(cacheBlob)
	if err != nil {
		t.Fatalf("create cache blob: %v", err)
	}
	if err := cf.Truncate(9 * 1024 * 1024 * 1024); err != nil {
		_ = cf.Close()
		t.Fatalf("truncate cache blob: %v", err)
	}
	_ = cf.Close()
	baseline := dirsSizeBytes([]string{cacheDir})
	if baseline < 9*1024*1024*1024 {
		t.Fatalf("expected pre-existing cache baseline >= 9GB, got %d", baseline)
	}

	type progressSample struct {
		pct    int
		detail string
	}
	updates := make(chan progressSample, 4)
	stop := make(chan struct{})
	done := make(chan struct{})
	go monitorVoiceEnvProgress(context.Background(), voiceSttProfile(), venvDir, cacheDir, baseline, 300*1024*1024, 10*time.Millisecond, stop, done, func(pct int, detail string) {
		select {
		case updates <- progressSample{pct: pct, detail: detail}:
		default:
		}
	})

	var updated progressSample
	select {
	case updated = <-updates:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for progress monitor update")
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("progress monitor did not stop")
	}
	if updated.pct < 54 || updated.pct > 56 {
		t.Fatalf("expected pre-existing 9GB cache to be excluded from STT progress, got %+v", updated)
	}
	if strings.Contains(updated.detail, "9.0 GB") {
		t.Fatalf("STT progress detail must not report pre-existing shared cache as written, got %q", updated.detail)
	}
	if !strings.Contains(updated.detail, "已写入 150 MB") {
		t.Fatalf("expected written venv bytes in detail, got %q", updated.detail)
	}
}

func TestAcquireRuntimeStepLockSerializesAndRespectsContext(t *testing.T) {
	mgr, _ := newTestManager(t, nil, nil)
	ctx := context.Background()
	releaseA, err := mgr.acquireRuntimeStepLock(ctx, protocol.RuntimeIDUV)
	if err != nil {
		t.Fatalf("acquire first lock: %v", err)
	}
	acquiredB := make(chan func(), 1)
	errCh := make(chan error, 1)
	go func() {
		release, err := mgr.acquireRuntimeStepLock(ctx, protocol.RuntimeIDUV)
		if err != nil {
			errCh <- err
			return
		}
		acquiredB <- release
	}()
	select {
	case release := <-acquiredB:
		release()
		t.Fatal("second acquire on same step must block while first holds the lock")
	case <-time.After(60 * time.Millisecond):
	}
	// Different step IDs are independent locks.
	releaseOther, err := mgr.acquireRuntimeStepLock(ctx, protocol.RuntimeIDPython)
	if err != nil {
		t.Fatalf("acquire independent step lock: %v", err)
	}
	releaseOther()
	// Waiting honors context cancellation.
	shortCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if _, err := mgr.acquireRuntimeStepLock(shortCtx, protocol.RuntimeIDUV); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline while lock held, got %v", err)
	}
	releaseA()
	select {
	case release := <-acquiredB:
		release()
	case err := <-errCh:
		t.Fatalf("second acquire failed after release: %v", err)
	case <-time.After(time.Second):
		t.Fatal("second acquire did not proceed after first release")
	}
}

// seedReadyRuntimeStubs pre-places every runtime except DSH so the chat chain blocks inside the
// isolated npm install unless a test supplies its own DSH binary.
func seedReadyRuntimeStubs(t *testing.T, rtDir string) {
	t.Helper()
	for _, rel := range []string{
		"node/node.exe",
		"node/node_modules/npm/bin/npm-cli.js",
		"uv/uv.exe",
		"python/cpython-3.12/python.exe",
		"bin/ffmpeg.exe",
		"llama/llama-server.exe",
	} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	smartTurnPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(smartTurnPath), 0o755); err != nil {
		t.Fatalf("mkdir smartturn: %v", err)
	}
	smartTurnFile, err := os.Create(smartTurnPath)
	if err != nil {
		t.Fatalf("create smartturn: %v", err)
	}
	if err := smartTurnFile.Truncate(protocol.SmartTurnModelSizeBytes); err != nil {
		_ = smartTurnFile.Close()
		t.Fatalf("truncate smartturn: %v", err)
	}
	_ = smartTurnFile.Close()
}

func seedVoiceSidecarStub(t *testing.T, root string) {
	t.Helper()
	writeVoiceRequirementsStub(t, filepath.Join(root, "sidecars", "voice"))
}

// stubVersionRunner answers version probes so pre-placed runtimes skip, and delegates everything else.
func stubVersionRunner(other func(ctx context.Context, name string, args []string) ([]byte, error)) *stubBootstrapRunner {
	return &stubBootstrapRunner{
		fn: func(ctx context.Context, _ []string, _ string, name string, args ...string) ([]byte, error) {
			if strings.HasSuffix(name, "node.exe") && len(args) == 1 && args[0] == "-v" {
				return []byte("v24.24.0"), nil
			}
			if len(args) == 1 && (args[0] == "-v" || args[0] == "--version" || args[0] == "-version") {
				return []byte("1.0.0"), nil
			}
			return other(ctx, name, args)
		},
	}
}

type blockingDSHRunner struct {
	calls       atomic.Int32
	started     chan struct{}
	cancelAck   chan struct{}
	release     chan struct{}
	releaseOnce sync.Once
	voiceCmd    atomic.Bool
	runner      *stubBootstrapRunner
}

func newBlockingDSHRunner(t *testing.T) *blockingDSHRunner {
	t.Helper()
	s := &blockingDSHRunner{
		started:   make(chan struct{}, 8),
		cancelAck: make(chan struct{}, 8),
		release:   make(chan struct{}),
	}
	t.Cleanup(s.unblock)
	s.runner = stubVersionRunner(func(ctx context.Context, name string, args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "npm-cli.js") {
			s.calls.Add(1)
			select {
			case s.started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			select {
			case s.cancelAck <- struct{}{}:
			default:
			}
			<-s.release
			return nil, ctx.Err()
		}
		if strings.Contains(joined, "venv") || strings.Contains(joined, "pip") || strings.Contains(joined, "sherpa") || strings.Contains(joined, "torch") || strings.Contains(name, ".venv") || strings.Contains(joined, "requirements-") {
			s.voiceCmd.Store(true)
		}
		return []byte("ok"), nil
	})
	return s
}

func (s *blockingDSHRunner) unblock() {
	s.releaseOnce.Do(func() { close(s.release) })
}

func TestEnsureRuntimeForFeaturesVoiceSwitchesNeverAutoInstallVoiceEnv(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	seedVoiceSidecarStub(t, root)
	s := newBlockingDSHRunner(t)
	mgr := newScopedManager(t, root, s.runner, nil)

	// 1. All switches off: no-op.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{})
	if st := mgr.BootstrapStatus(); st.Active {
		t.Fatalf("expected all-off features to start nothing, got %+v", st)
	}

	// 2. Speak-only switch must not auto-start any chat or voice chain.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{VoiceSpeakEnabled: true})
	time.Sleep(30 * time.Millisecond)
	if st := mgr.BootstrapStatus(); st.Active {
		t.Fatalf("voiceSpeak must not auto-start runtime chains, got %+v", st)
	}
	if s.calls.Load() != 0 || s.voiceCmd.Load() {
		t.Fatalf("voiceSpeak must not invoke any install command, dsh=%d voice=%v", s.calls.Load(), s.voiceCmd.Load())
	}

	// 3. Voice call alone is an independent voice-input switch: it never starts the chat runtime
	// chain nor any voice env install command (AND semantics: only AI chat owns the chat chain).
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{VoiceCallEnabled: true})
	time.Sleep(30 * time.Millisecond)
	if st := mgr.BootstrapStatus(); st.Active {
		t.Fatalf("voiceCall alone must not auto-start runtime chains, got %+v", st)
	}
	if s.calls.Load() != 0 || s.voiceCmd.Load() {
		t.Fatalf("voiceCall alone must not invoke any install command, dsh=%d voice=%v", s.calls.Load(), s.voiceCmd.Load())
	}

	// 4. AI chat switch starts only the chat runtime chain; voice env steps stay pending.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true, VoiceCallEnabled: true})
	select {
	case <-s.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chat DSH chain to start")
	}
	st := mgr.BootstrapStatus()
	if !st.Active || st.Scope != protocol.BootstrapScopeChat {
		t.Fatalf("expected active chat-scope bootstrap, got %+v", st)
	}
	if st.Steps[0].Status != "skipped" || st.Steps[1].Status != "running" || st.Steps[5].Status != "skipped" {
		t.Fatalf("expected chat steps node skipped / dsh running / llama skipped, got %+v", st.Steps)
	}
	for _, idx := range []int{2, 3, 4, 6, 7, 8} {
		if st.Steps[idx].Status != "pending" {
			t.Fatalf("expected voice step %d (%s) pending while ai chat is on, got %+v", idx, st.Steps[idx].ID, st.Steps[idx])
		}
	}
	if s.voiceCmd.Load() {
		t.Fatal("ai chat switch must not invoke voice env install commands")
	}

	// 5. Turning switches off quietly cancels the auto chat chain; re-enabling AI chat mid-cancel resumes it.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{})
	select {
	case <-s.cancelAck:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for off-cancel to reach the npm subprocess")
	}
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true, VoiceCallEnabled: true})
	s.unblock()
	select {
	case <-s.started:
	case <-time.After(3 * time.Second):
		t.Fatal("expected re-enabled chat chain to be resumed after off-cancel")
	}
	if got := s.calls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 npm attempts (initial + resumed), got %d", got)
	}
	if !mgr.CancelRuntimeBootstrap() {
		t.Fatal("expected active resumed chat chain to be cancellable")
	}
	final := waitBootstrapDone(t, mgr)
	if final.Error != "" || final.Steps[1].Status != "cancelled" || final.Steps[7].Status != "pending" || final.Steps[8].Status != "pending" {
		t.Fatalf("expected clean cancelled chat step with voice env untouched, got %+v", final)
	}
}

func TestEnsureRuntimeForFeaturesStartsOnlyChatChainsAndVoiceNeedsManualScope(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	seedVoiceSidecarStub(t, root)

	llamaZip := makeTestZipBytes(t, map[string]string{"llama-server.exe": "llama-bin"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/llama.zip" {
			http.ServeContent(w, r, "llama.zip", time.Now(), bytes.NewReader(llamaZip))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	dshStarted := make(chan struct{}, 4)
	venvStarted := make(chan struct{}, 4)
	cancelAck := make(chan struct{}, 8)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var dshCalls atomic.Int32
	var voiceCmd atomic.Bool
	runner := stubVersionRunner(func(ctx context.Context, name string, args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "npm-cli.js"):
			dshCalls.Add(1)
			select {
			case dshStarted <- struct{}{}:
			default:
			}
			<-ctx.Done()
			select {
			case cancelAck <- struct{}{}:
			default:
			}
			<-release
			return nil, ctx.Err()
		case len(args) > 0 && args[0] == "venv":
			select {
			case venvStarted <- struct{}{}:
			default:
			}
			<-ctx.Done()
			select {
			case cancelAck <- struct{}{}:
			default:
			}
			<-release
			return nil, ctx.Err()
		case strings.Contains(joined, "pip") || strings.Contains(joined, "requirements-") || strings.Contains(name, ".venv"):
			voiceCmd.Store(true)
		}
		return []byte("ok"), nil
	})
	mgr := newScopedManager(t, root, runner, func(cfg *Config) {
		cfg.RuntimeCatalog = []CatalogItem{
			{ID: protocol.RuntimeIDNode, Kind: KindRuntime, Name: "Node.js", Version: "24", DownloadURL: srv.URL + "/node.zip", RelPath: "_downloads/node.zip", ExtractSubdir: "node", VerifyRelBin: "node/node.exe"},
			{ID: protocol.RuntimeIDLlama, Kind: KindRuntime, Name: "llama.cpp", Version: "b13385", DownloadURL: srv.URL + "/llama.zip", SHA256: sha256Hex(llamaZip), RequireChecksum: true, RelPath: "_downloads/llama.zip", ExtractSubdir: "llama", VerifyRelBin: "llama/llama-server.exe"},
		}
	})

	// Voice switches only: nothing auto-starts.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{VoiceSpeakEnabled: true})
	time.Sleep(30 * time.Millisecond)
	if st := mgr.BootstrapStatus(); st.Active {
		t.Fatalf("expected no auto chain for voiceSpeak, got %+v", st)
	}

	// Chat switch starts chat chains only; voice env steps remain pending.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true, VoiceSpeakEnabled: true})
	select {
	case <-dshStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chat DSH chain to start")
	}
	chatOnly := mgr.BootstrapStatus()
	if !chatOnly.Active || chatOnly.Scope != protocol.BootstrapScopeChat {
		t.Fatalf("expected active chat-scope bootstrap, got %+v", chatOnly)
	}
	if chatOnly.Steps[1].Status != "running" {
		t.Fatalf("expected DSH step running, got %+v", chatOnly.Steps[1])
	}
	for _, idx := range []int{2, 3, 4, 6, 7, 8} {
		if chatOnly.Steps[idx].Status != "pending" {
			t.Fatalf("expected voice step %d (%s) pending before manual scope, got %+v", idx, chatOnly.Steps[idx].ID, chatOnly.Steps[idx])
		}
	}

	// Re-requesting an already running scope is an idempotent no-op.
	if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeChat); err != nil {
		t.Fatalf("expected idempotent duplicate chat scope to succeed, got %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if got := dshCalls.Load(); got != 1 {
		t.Fatalf("expected DSH subprocess started exactly once, got %d", got)
	}

	// Single-component download of a running chain's component is rejected; completed chains stay open.
	if err := mgr.StartDownload(context.Background(), KindRuntime, protocol.RuntimeIDNode, false); !errors.Is(err, ErrAlreadyDownloading) {
		t.Fatalf("expected runtime-node single download blocked while chat chain runs, got %v", err)
	}
	llamaDeadline := time.Now().Add(3 * time.Second)
	for {
		err := mgr.StartDownload(context.Background(), KindRuntime, protocol.RuntimeIDLlama, false)
		if errors.Is(err, ErrAlreadyDownloading) {
			if time.Now().After(llamaDeadline) {
				t.Fatal("llama chain never released the component for single download")
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if err != nil {
			t.Fatalf("expected single runtime download of non-running llama chain to be allowed, got %v", err)
		}
		break
	}
	if prog := waitDownloadDone(t, mgr, KindRuntime, protocol.RuntimeIDLlama); prog.Error != "" {
		t.Fatalf("expected allowed llama single download to complete, got %+v", prog)
	}

	// Manual voice-stt scope starts only the STT chain concurrently with the running chat chain.
	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeVoiceStt); err != nil {
		t.Fatalf("manual voice-stt bootstrap failed: %v", err)
	}
	select {
	case <-venvStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for manual STT env chain to start")
	}
	both := mgr.BootstrapStatus()
	if !both.Active || both.Scope != protocol.BootstrapScopeAll {
		t.Fatalf("expected concurrently running chat+voice-stt chains with scope=all, got %+v", both)
	}
	if both.Steps[1].Status != "running" || both.Steps[7].Status != "running" {
		t.Fatalf("expected DSH and STT env steps running concurrently, got %+v", both.Steps)
	}
	if both.Steps[8].Status != "pending" {
		t.Fatalf("voice-stt scope must not start TTS env step, got %+v", both.Steps[8])
	}
	if voiceCmd.Load() {
		t.Fatal("voice-stt scope must not invoke pip or TTS env commands")
	}

	if !mgr.CancelRuntimeBootstrap() {
		t.Fatal("expected cancel to report active chains")
	}
	unblock()
	final := waitBootstrapDone(t, mgr)
	if final.Active || final.Error != "" || !final.Cancelled {
		t.Fatalf("expected clean cancelled bootstrap after cancelling all chains, got %+v", final)
	}
	if final.Steps[1].Status != "cancelled" || final.Steps[7].Status != "cancelled" || final.Steps[8].Status != "pending" {
		t.Fatalf("expected DSH and STT env steps cancelled with TTS env pending, got %+v", final.Steps)
	}
}

func TestEnsureRuntimeForFeaturesSkipsAlreadyVerifiedChains(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	dshEntry := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "bin", "dsh.js")
	if err := os.MkdirAll(filepath.Dir(dshEntry), 0o755); err != nil {
		t.Fatalf("mkdir dsh: %v", err)
	}
	if err := os.WriteFile(dshEntry, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write dsh entry: %v", err)
	}

	var probeCalls atomic.Int32
	runner := &stubBootstrapRunner{
		fn: func(_ context.Context, _ []string, _ string, name string, args ...string) ([]byte, error) {
			probeCalls.Add(1)
			if strings.HasSuffix(name, "node.exe") && len(args) == 1 && args[0] == "-v" {
				return []byte("v24.24.0"), nil
			}
			return []byte("1.0.0"), nil
		},
	}
	mgr := newScopedManager(t, root, runner, nil)

	flags := protocol.CompanionFeatures{AIChatEnabled: true, VoiceSpeakEnabled: true, VoiceCallEnabled: true}
	mgr.EnsureRuntimeForFeatures(flags)
	first := waitBootstrapDone(t, mgr)
	if first.Error != "" {
		t.Fatalf("expected all chat components to be detected ready, got %+v", first)
	}
	for _, idx := range []int{0, 1, 5} {
		if first.Steps[idx].Status != "skipped" {
			t.Fatalf("expected chat step %d (%s) verified skipped, got %+v", idx, first.Steps[idx].ID, first.Steps[idx])
		}
	}
	for _, idx := range []int{2, 3, 4, 6, 7, 8} {
		if first.Steps[idx].Status != "pending" {
			t.Fatalf("expected voice step %d (%s) pending from auto ensure, got %+v", idx, first.Steps[idx].ID, first.Steps[idx])
		}
	}
	callsAfterFirst := probeCalls.Load()
	if callsAfterFirst == 0 {
		t.Fatal("expected first ensure to probe chat runtimes")
	}

	// Feature toggles call ensure repeatedly: verified chains must not restart or re-probe.
	mgr.EnsureRuntimeForFeatures(flags)
	if status := mgr.BootstrapStatus(); status.Active {
		t.Fatalf("expected verified chains not to restart on repeated ensure, got %+v", status)
	}
	time.Sleep(50 * time.Millisecond)
	if got := probeCalls.Load(); got != callsAfterFirst {
		t.Fatalf("expected no extra runtime probes after repeated ensure, got %d vs %d", got, callsAfterFirst)
	}

	// An explicit manual voice bootstrap re-verifies voice runtimes (env steps skip without sidecar).
	if err := mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoice); err != nil {
		t.Fatalf("start manual voice bootstrap: %v", err)
	}
	manual := waitBootstrapDone(t, mgr)
	if manual.Error != "" || manual.Scope != protocol.BootstrapScopeVoice {
		t.Fatalf("expected manual voice bootstrap to succeed, got %+v", manual)
	}
	for _, idx := range []int{2, 3, 4, 6, 7, 8} {
		if manual.Steps[idx].Status != "skipped" {
			t.Fatalf("expected manual voice step %d (%s) skipped, got %+v", idx, manual.Steps[idx].ID, manual.Steps[idx])
		}
	}
	if got := probeCalls.Load(); got <= callsAfterFirst {
		t.Fatalf("expected manual bootstrap to re-probe voice runtimes, got %d <= %d", got, callsAfterFirst)
	}
}

func TestEnsureRuntimeForFeaturesFailedAutoChainLatchesUntilReenabled(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	seedVoiceSidecarStub(t, root)

	var npmCalls atomic.Int32
	runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "npm-cli.js") {
			npmCalls.Add(1)
			return nil, errors.New("npm install boom")
		}
		return []byte("ok"), nil
	})
	mgr := newScopedManager(t, root, runner, nil)

	chatOn := protocol.CompanionFeatures{AIChatEnabled: true}
	mgr.EnsureRuntimeForFeatures(chatOn)
	first := waitBootstrapDone(t, mgr)
	if first.Error == "" || first.Steps[1].Status != "failed" {
		t.Fatalf("expected DSH step failed, got %+v", first)
	}
	calls := npmCalls.Load()
	if calls == 0 {
		t.Fatal("expected npm install attempts on first ensure")
	}

	// Repeated ensure (unrelated toggle) must not silently retry a latched failed auto chain.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true, VoiceSpeakEnabled: true})
	time.Sleep(30 * time.Millisecond)
	if st := mgr.BootstrapStatus(); st.Active {
		t.Fatalf("latched failed auto chain must not restart on unrelated ensure, got %+v", st)
	}
	if got := npmCalls.Load(); got != calls {
		t.Fatalf("expected failed auto chain to stay latched across unrelated ensure, got %d attempts", got)
	}
	if st := mgr.BootstrapStatus(); st.Steps[7].Status != "pending" || st.Steps[8].Status != "pending" {
		t.Fatalf("voice env steps must stay pending, got %+v", st.Steps)
	}

	// Turning the chat scope off clears the latch; re-enabling retries the install once.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{})
	mgr.EnsureRuntimeForFeatures(chatOn)
	second := waitBootstrapDone(t, mgr)
	if second.Error == "" || second.Steps[1].Status != "failed" {
		t.Fatalf("expected re-enabled chat scope to retry and fail again, got %+v", second)
	}
	retryCalls := npmCalls.Load()
	if retryCalls <= calls {
		t.Fatalf("expected exactly one retry after re-enable, got %d (before %d)", retryCalls, calls)
	}
	time.Sleep(30 * time.Millisecond)
	if got := npmCalls.Load(); got != retryCalls {
		t.Fatalf("expected no additional retries after latched failure, got %d vs %d", got, retryCalls)
	}
}

func TestManualBootstrapDuringOffCancelResumesAsManualChain(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	seedVoiceSidecarStub(t, root)
	s := newBlockingDSHRunner(t)
	mgr := newScopedManager(t, root, s.runner, nil)

	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true})
	select {
	case <-s.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial chat chain")
	}
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{})
	select {
	case <-s.cancelAck:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for off-cancel")
	}
	// Manual bootstrap lands while the auto chain is quietly winding down: must be resumed, not swallowed.
	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeChat); err != nil {
		t.Fatalf("manual bootstrap during off-cancel: %v", err)
	}
	s.unblock()
	select {
	case <-s.started:
	case <-time.After(3 * time.Second):
		t.Fatal("manual bootstrap during off-cancel was swallowed")
	}
	if got := s.calls.Load(); got != 2 {
		t.Fatalf("expected 2 npm attempts (auto + manual resume), got %d", got)
	}
	// A manual chain is not tied to feature switches: turning switches off must keep it running.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{})
	if status := mgr.BootstrapStatus(); !status.Active {
		t.Fatalf("manual resumed chain must not be cancelled by switch-off ensure, got %+v", status)
	}
	if !mgr.CancelRuntimeBootstrap() {
		t.Fatal("expected manual resumed chain to be cancellable")
	}
	final := waitBootstrapDone(t, mgr)
	if !final.Cancelled || final.Error != "" || final.Steps[1].Status != "cancelled" {
		t.Fatalf("expected explicit cancelled final status, got %+v", final)
	}
	if final.Steps[1].Detail != "用户已取消" {
		t.Fatalf("expected explicit cancel detail, got %q", final.Steps[1].Detail)
	}
}

func TestCancelDuringOffCancelWinsAsExplicitCancel(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	seedVoiceSidecarStub(t, root)
	s := newBlockingDSHRunner(t)
	mgr := newScopedManager(t, root, s.runner, nil)

	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true})
	select {
	case <-s.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial chat chain")
	}
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{})
	select {
	case <-s.cancelAck:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for off-cancel")
	}
	// An explicit cancel during the silent off-cancel window must be reported and end as cancelled.
	if !mgr.CancelRuntimeBootstrap() {
		t.Fatal("expected winding chain to report cancelled")
	}
	s.unblock()
	final := waitBootstrapDone(t, mgr)
	if final.Error != "" || !final.Cancelled || final.Steps[1].Status != "cancelled" {
		t.Fatalf("expected explicit cancelled final status, got %+v", final)
	}
	if final.Steps[1].Detail != "用户已取消" {
		t.Fatalf("expected explicit cancel detail, got %q", final.Steps[1].Detail)
	}
}

func TestCancelDuringManualResumeWindowWinsAsExplicitCancel(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	seedReadyRuntimeStubs(t, rtDir)
	seedVoiceSidecarStub(t, root)
	s := newBlockingDSHRunner(t)
	mgr := newScopedManager(t, root, s.runner, nil)

	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true})
	select {
	case <-s.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial chat chain")
	}
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{})
	select {
	case <-s.cancelAck:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for off-cancel")
	}
	// Manual bootstrap takes over the winding auto chain...
	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeChat); err != nil {
		t.Fatalf("manual bootstrap during off-cancel: %v", err)
	}
	// ...but an explicit cancel arriving before the chain settles must still win: no relaunch.
	if !mgr.CancelRuntimeBootstrap() {
		t.Fatal("expected manual-resumed winding chain to report cancelled")
	}
	s.unblock()
	final := waitBootstrapDone(t, mgr)
	if final.Error != "" || !final.Cancelled || final.Steps[1].Status != "cancelled" {
		t.Fatalf("expected explicit cancelled final status, got %+v", final)
	}
	if final.Steps[1].Detail != "用户已取消" {
		t.Fatalf("expected explicit cancel detail, got %q", final.Steps[1].Detail)
	}
	if got := s.calls.Load(); got != 1 {
		t.Fatalf("explicit cancel must suppress manual relaunch, got %d npm attempts", got)
	}
	// Explicit cancel latches the chain: re-enabling the switch does not auto-restart it.
	mgr.EnsureRuntimeForFeatures(protocol.CompanionFeatures{AIChatEnabled: true})
	if status := mgr.BootstrapStatus(); status.Active {
		t.Fatalf("cancelled chain must stay latched on feature re-enable, got %+v", status)
	}
	if got := s.calls.Load(); got != 1 {
		t.Fatalf("latched chain must not relaunch, got %d npm attempts", got)
	}
}

func writeQwenTTSModelFixture(t *testing.T, dir, modelType string, speakers map[string]int) {
	t.Helper()
	files := map[string]string{
		"model.safetensors":                         "weights-" + modelType,
		"speech_tokenizer/model.safetensors":        "tok-" + modelType,
		"tokenizer_config.json":                     `{}`,
		"vocab.json":                                `{}`,
		"merges.txt":                                "a b\n",
		"generation_config.json":                    `{}`,
		"preprocessor_config.json":                  `{}`,
		"speech_tokenizer/config.json":              `{}`,
		"speech_tokenizer/preprocessor_config.json": `{}`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := map[string]any{}
	if modelType != "" {
		cfg["tts_model_type"] = modelType
	}
	if speakers != nil {
		cfg["talker_config"] = map[string]any{"spk_id": speakers}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestImportLocalTTSModelValidationCopyAndDiscovery(t *testing.T) {
	ctx := context.Background()
	mgr, root := newTestManager(t, []CatalogItem{
		{ID: protocol.DefaultTTSModelID, Kind: KindModel, Slot: "tts", Name: "0.6B Base", Version: "v1", RelPath: "tts/qwen3-tts-0.6b-base/model.safetensors"},
	}, nil)
	modelsDir := filepath.Join(root, "models")

	// Success: import a Base clone model folder (official layout, plus VCS/cache dirs that must be skipped).
	baseSrc := filepath.Join(root, "downloads", "Qwen3-TTS-12Hz-1.7B-Base")
	writeQwenTTSModelFixture(t, baseSrc, "base", nil)
	for _, skipped := range []string{".git/HEAD", ".cache/huggingface/lock"} {
		full := filepath.Join(baseSrc, filepath.FromSlash(skipped))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("skip-me"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	baseView, err := mgr.ImportLocalTTSModel(ctx, baseSrc)
	if err != nil {
		t.Fatalf("import base model: %v", err)
	}
	if baseView.ID != "local-tts-Qwen3-TTS-12Hz-1.7B-Base" || baseView.ModelType != "base" || baseView.Status != "ready" || !baseView.ReadOnly {
		t.Fatalf("unexpected imported base view: %+v", baseView)
	}
	if len(baseView.Speakers) != 0 || baseView.HardwareTag != "本地导入" {
		t.Fatalf("imported base model must have no speakers and 本地导入 tag: %+v", baseView)
	}
	copiedDir := filepath.Join(modelsDir, "tts", "Qwen3-TTS-12Hz-1.7B-Base")
	if _, err := os.Stat(filepath.Join(copiedDir, "model.safetensors")); err != nil {
		t.Fatalf("expected copied weights in models dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(copiedDir, "speech_tokenizer", "model.safetensors")); err != nil {
		t.Fatalf("expected copied speech tokenizer weights: %v", err)
	}
	for _, skipped := range []string{".git", ".cache"} {
		if _, err := os.Stat(filepath.Join(copiedDir, skipped)); !os.IsNotExist(err) {
			t.Fatalf("expected %s skipped during import, stat err=%v", skipped, err)
		}
	}
	if _, err := os.Stat(filepath.Join(baseSrc, "model.safetensors")); err != nil {
		t.Fatalf("source folder must remain untouched: %v", err)
	}
	tsEntries, err := os.ReadDir(filepath.Join(modelsDir, "tts"))
	if err != nil {
		t.Fatalf("read tts dir: %v", err)
	}
	for _, ent := range tsEntries {
		if strings.HasPrefix(ent.Name(), ".importing-") {
			t.Fatalf("staging dir leaked after successful import: %s", ent.Name())
		}
	}

	listResp, err := mgr.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels after import: %v", err)
	}
	byID := make(map[string]protocol.ModelView, len(listResp.Items))
	for _, it := range listResp.Items {
		byID[it.ID] = it
	}
	if _, ok := byID[baseView.ID]; !ok {
		t.Fatalf("expected imported base model in ListModels, got %+v", listResp.Items)
	}

	// Success: import a custom_voice fine-tuned folder with built-in speakers.
	cvSrc := filepath.Join(root, "downloads", "custom-voice-demo")
	writeQwenTTSModelFixture(t, cvSrc, "custom_voice", map[string]int{"voice_b": 2, "voice_a": 1})
	cvView, err := mgr.ImportLocalTTSModel(ctx, cvSrc)
	if err != nil {
		t.Fatalf("import custom_voice model: %v", err)
	}
	if cvView.ID != "local-tts-custom-voice-demo" || cvView.ModelType != "custom_voice" {
		t.Fatalf("unexpected imported custom_voice view: %+v", cvView)
	}
	if !reflect.DeepEqual(cvView.Speakers, []string{"voice_a", "voice_b"}) {
		t.Fatalf("expected sorted speakers for imported custom_voice, got %v", cvView.Speakers)
	}

	// Duplicate import of the same folder name -> user-fixable conflict error.
	if _, err := mgr.ImportLocalTTSModel(ctx, baseSrc); err == nil {
		t.Fatal("expected duplicate import to fail")
	} else {
		var importErr *ModelImportError
		if !errors.As(err, &importErr) || !strings.Contains(importErr.Message, "已存在同名文件夹") {
			t.Fatalf("expected ModelImportError for duplicate import, got %v", err)
		}
	}

	// Missing tts_model_type is treated as base (same default as the voice sidecar).
	noTypeSrc := filepath.Join(root, "downloads", "no-type-base")
	writeQwenTTSModelFixture(t, noTypeSrc, "", nil)
	noTypeView, err := mgr.ImportLocalTTSModel(ctx, noTypeSrc)
	if err != nil || noTypeView.ModelType != "base" {
		t.Fatalf("expected missing tts_model_type to import as base, got %+v err=%v", noTypeView, err)
	}

	// Validation failures.
	missingSrc := filepath.Join(root, "downloads", "missing-files")
	if err := os.MkdirAll(missingSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(missingSrc, "config.json"), []byte(`{"tts_model_type":"base"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unsupportedSrc := filepath.Join(root, "downloads", "voice-design-demo")
	writeQwenTTSModelFixture(t, unsupportedSrc, "voice_design", nil)
	emptySpkSrc := filepath.Join(root, "downloads", "custom-no-speakers")
	writeQwenTTSModelFixture(t, emptySpkSrc, "custom_voice", map[string]int{})
	nonIntSpkSrc := filepath.Join(root, "downloads", "custom-non-int-speakers")
	writeQwenTTSModelFixture(t, nonIntSpkSrc, "custom_voice", nil)
	if err := os.WriteFile(filepath.Join(nonIntSpkSrc, "config.json"), []byte(`{"tts_model_type":"custom_voice","talker_config":{"spk_id":{"loud":"yes","flag":true}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalogNameSrc := filepath.Join(root, "downloads", "qwen3-tts-0.6b-base")
	writeQwenTTSModelFixture(t, catalogNameSrc, "base", nil)
	notDirSrc := filepath.Join(root, "downloads", "plain-file.txt")
	if err := os.WriteFile(notDirSrc, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	invalidCases := []struct{ name, source, wantSub string }{
		{"empty", "   ", "请填写"},
		{"relative", "downloads/Qwen3-TTS-12Hz-1.7B-Base", "绝对路径"},
		{"missing path", filepath.Join(root, "downloads", "does-not-exist"), "找不到"},
		{"not dir", notDirSrc, "找不到"},
		{"missing files", missingSrc, "缺少文件"},
		{"unsupported type", unsupportedSrc, "不支持的模型类型"},
		{"empty speakers", emptySpkSrc, "音色槽"},
		{"non-int speakers", nonIntSpkSrc, "音色槽"},
		{"catalog dir name", catalogNameSrc, "内置模型目录冲突"},
	}
	for _, tc := range invalidCases {
		_, err := mgr.ImportLocalTTSModel(ctx, tc.source)
		if err == nil {
			t.Fatalf("%s: expected import error", tc.name)
		}
		var importErr *ModelImportError
		if !errors.As(err, &importErr) {
			t.Fatalf("%s: expected ModelImportError, got %v", tc.name, err)
		}
		if !strings.Contains(err.Error(), tc.wantSub) {
			t.Fatalf("%s: error %q should contain %q", tc.name, err.Error(), tc.wantSub)
		}
	}
}

// createDirLink makes a directory symlink (a junction on Windows, which needs no extra privilege) for link tests.
func createDirLink(t *testing.T, link, target string) bool {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Logf("mklink /J failed: %v: %s", err, out)
			return false
		}
		return true
	}
	if err := os.Symlink(target, link); err != nil {
		t.Logf("os.Symlink failed: %v", err)
		return false
	}
	return true
}

func TestImportLocalTTSModelDirectoryLinksStagingAndSourceTarget(t *testing.T) {
	ctx := context.Background()
	mgr, root := newTestManager(t, []CatalogItem{
		{ID: protocol.DefaultTTSModelID, Kind: KindModel, Slot: "tts", Name: "0.6B Base", Version: "v1", RelPath: "tts/qwen3-tts-0.6b-base/model.safetensors"},
	}, nil)
	modelsDir := filepath.Join(root, "models")

	// Root junction/symlink: the real folder is copied while the link name becomes the imported folder name.
	realSrc := filepath.Join(root, "downloads", "real-base-store")
	writeQwenTTSModelFixture(t, realSrc, "base", nil)
	linkedSrc := filepath.Join(root, "downloads", "Linked-Qwen-Base")
	if !createDirLink(t, linkedSrc, realSrc) {
		t.Skip("directory links are not available in this environment")
	}
	linkedView, err := mgr.ImportLocalTTSModel(ctx, linkedSrc)
	if err != nil {
		t.Fatalf("import through root directory link: %v", err)
	}
	if linkedView.ID != "local-tts-Linked-Qwen-Base" || linkedView.ModelType != "base" || linkedView.Status != "ready" {
		t.Fatalf("unexpected view importing through root link: %+v", linkedView)
	}
	copiedDir := filepath.Join(modelsDir, "tts", "Linked-Qwen-Base")
	if _, err := os.Stat(filepath.Join(copiedDir, "speech_tokenizer", "model.safetensors")); err != nil {
		t.Fatalf("expected real files copied from linked root: %v", err)
	}
	info, lstatErr := os.Lstat(copiedDir)
	if lstatErr != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("imported folder must be a real directory, lstat err=%v", lstatErr)
	}

	// Importing a folder that already lives in the model dir must be refused before the same-name check.
	if _, err := mgr.ImportLocalTTSModel(ctx, copiedDir); err == nil || !strings.Contains(err.Error(), "无需重复导入") {
		t.Fatalf("expected already-in-models-dir error, got %v", err)
	}

	// Junction as an intermediate path component (e.g. D:\models -> E:\models) must work too: OS path
	// resolution follows it, whereas filepath.EvalSymlinks cannot traverse intermediate junctions.
	driveReal := filepath.Join(root, "drive-real")
	midModel := filepath.Join(driveReal, "Mid-Qwen-Base")
	writeQwenTTSModelFixture(t, midModel, "base", nil)
	driveLink := filepath.Join(root, "drive-link")
	if !createDirLink(t, driveLink, driveReal) {
		t.Skip("directory links are not available in this environment")
	}
	midView, err := mgr.ImportLocalTTSModel(ctx, filepath.Join(driveLink, "Mid-Qwen-Base"))
	if err != nil {
		t.Fatalf("import through intermediate junction: %v", err)
	}
	if midView.ID != "local-tts-Mid-Qwen-Base" || midView.ModelType != "base" {
		t.Fatalf("unexpected view importing through intermediate junction: %+v", midView)
	}
	if _, err := os.Stat(filepath.Join(modelsDir, "tts", "Mid-Qwen-Base", "config.json")); err != nil {
		t.Fatalf("expected files copied through intermediate junction: %v", err)
	}

	// Nested directory link inside the model folder is rejected instead of producing a partial copy.
	tokStore := filepath.Join(root, "downloads", "tok-store")
	if err := os.MkdirAll(tokStore, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(tokStore, "model.safetensors"), []byte("tok"), 0o644)
	_ = os.WriteFile(filepath.Join(tokStore, "config.json"), []byte(`{}`), 0o644)
	_ = os.WriteFile(filepath.Join(tokStore, "preprocessor_config.json"), []byte(`{}`), 0o644)
	nestedSrc := filepath.Join(root, "downloads", "nested-link-model")
	writeQwenTTSModelFixture(t, nestedSrc, "base", nil)
	if err := os.RemoveAll(filepath.Join(nestedSrc, "speech_tokenizer")); err != nil {
		t.Fatal(err)
	}
	if !createDirLink(t, filepath.Join(nestedSrc, "speech_tokenizer"), tokStore) {
		t.Skip("directory links are not available in this environment")
	}
	if _, err := mgr.ImportLocalTTSModel(ctx, nestedSrc); err == nil {
		t.Fatal("expected nested directory link to be rejected")
	} else {
		var importErr *ModelImportError
		if !errors.As(err, &importErr) || !strings.Contains(importErr.Message, "子目录") {
			t.Fatalf("expected ModelImportError about nested directory link, got %v", err)
		}
	}
	if _, statErr := os.Lstat(filepath.Join(modelsDir, "tts", "nested-link-model")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected import must not leave a target folder, stat err=%v", statErr)
	}

	// Abandoned staging dirs from a crashed import are cleared on the next import.
	staleStaging := filepath.Join(modelsDir, "tts", ".importing-999-1")
	if err := os.MkdirAll(staleStaging, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * staleImportStagingAge)
	if err := os.Chtimes(staleStaging, old, old); err != nil {
		t.Fatal(err)
	}
	freshSrc := filepath.Join(root, "downloads", "after-stale-model")
	writeQwenTTSModelFixture(t, freshSrc, "base", nil)
	if _, err := mgr.ImportLocalTTSModel(ctx, freshSrc); err != nil {
		t.Fatalf("import after stale staging: %v", err)
	}
	if _, statErr := os.Lstat(staleStaging); !os.IsNotExist(statErr) {
		t.Fatalf("expected stale staging dir removed, stat err=%v", statErr)
	}
}

func TestLocalTTSExternalScanThroughJunctionModelsDir(t *testing.T) {
	ctx := context.Background()
	mgr, root := newTestManager(t, []CatalogItem{
		{ID: protocol.DefaultTTSModelID, Kind: KindModel, Slot: "tts", Name: "0.6B Base", Version: "v1", RelPath: "tts/qwen3-tts-0.6b-base/model.safetensors"},
	}, nil)
	realModels := filepath.Join(root, "real-models")
	extDir := filepath.Join(realModels, "tts", "ext-base-via-junction")
	writeQwenTTSModelFixture(t, extDir, "base", nil)
	linkModels := filepath.Join(root, "linked-models")
	if !createDirLink(t, linkModels, realModels) {
		t.Skip("directory links are not available in this environment")
	}
	if _, err := mgr.SetModelsDir(ctx, linkModels); err != nil {
		t.Fatalf("SetModelsDir through junction: %v", err)
	}
	resp, err := mgr.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	found := false
	for _, it := range resp.Items {
		if it.ID == "local-tts-ext-base-via-junction" && it.ModelType == "base" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected external base model discovered through junction models dir, got %+v", resp.Items)
	}

	// Import into the junction-backed models dir must land in the real folder and be discovered.
	src := filepath.Join(root, "downloads", "Qwen-Into-Junction-Models")
	writeQwenTTSModelFixture(t, src, "base", nil)
	view, err := mgr.ImportLocalTTSModel(ctx, src)
	if err != nil {
		t.Fatalf("import into junction-backed models dir: %v", err)
	}
	if view.ID != "local-tts-Qwen-Into-Junction-Models" || view.ModelType != "base" {
		t.Fatalf("unexpected view importing into junction-backed models dir: %+v", view)
	}
	if _, err := os.Stat(filepath.Join(realModels, "tts", "Qwen-Into-Junction-Models", "model.safetensors")); err != nil {
		t.Fatalf("expected imported files in real models folder: %v", err)
	}
}
