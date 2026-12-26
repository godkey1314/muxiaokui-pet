package diaglog

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	voiceSidecarMaxBytes int64 = 5 << 20
	playerEventsMaxBytes int64 = 2 << 20
	maxTailReadBytes     int64 = 512 << 10

	defaultQueryLimit = 200
	maxQueryLimit     = 1000

	rfc3339MillisLayout = "2006-01-02T15:04:05.000Z07:00"
)

// ErrInvalidInput indicates malformed or out-of-policy diagnostic log queries or client events.
var ErrInvalidInput = errors.New("invalid diagnostic log input")

type sourceFileSpec struct {
	filename      string
	defaultModule string
}

type sourceSpec struct {
	id       string
	label    string
	filename string
	files    []sourceFileSpec
}

// Strict compile-time allowlist prevents path traversal; external callers may only select by ID.
var allowedSources = []sourceSpec{
	{
		id:       "server",
		label:    "后端服务",
		filename: "server.log",
		files: []sourceFileSpec{
			{filename: "server.log"},
		},
	},
	{
		id:       "voice",
		label:    "语音引擎",
		filename: "voice-sidecar.log",
		files: []sourceFileSpec{
			{filename: "voice-sidecar.log"},
		},
	},
	{
		id:       "player",
		label:    "桌宠播放",
		filename: "player-events.log",
		files: []sourceFileSpec{
			{filename: "player-events.log"},
		},
	},
	{
		id:       "desktop",
		label:    "桌面壳",
		filename: "desktop.log, studio.log",
		files: []sourceFileSpec{
			{filename: "desktop.log", defaultModule: "desktop"},
			{filename: "studio.log", defaultModule: "studio"},
		},
	},
}

// QueryOptions filters diagnostic log entries returned by Service.Query and Service.ExportText.
type QueryOptions struct {
	Source string // "" | "all" | "server" | "voice" | "player" | "desktop"
	Level  string // "" | "all" | "warn" | "error"
	Query  string // case-insensitive substring match
	Limit  int    // default 200, max 1000
}

// Service manages diagnostic log persistence, sanitized multi-source queries, and report export.
type Service struct {
	logsDir      string
	voiceFile    *RotatingFileWriter
	voiceMu      sync.Mutex
	voiceWriters []*sanitizingLineWriter
	voiceClosed  bool
	playerWriter *RotatingFileWriter
	closeOnce    sync.Once
}

// NewService constructs a diagnostic log service scoped strictly to logsDir.
func NewService(logsDir string) *Service {
	dir := strings.TrimSpace(logsDir)
	if dir == "" {
		dir = filepath.Join(".runtime", "logs")
	}
	if abs, err := filepath.Abs(filepath.Clean(dir)); err == nil {
		dir = abs
	}
	voiceFile := NewRotatingFileWriter(filepath.Join(dir, "voice-sidecar.log"), voiceSidecarMaxBytes)
	playerFile := NewRotatingFileWriter(filepath.Join(dir, "player-events.log"), playerEventsMaxBytes)
	return &Service{
		logsDir:      dir,
		voiceFile:    voiceFile,
		playerWriter: playerFile,
	}
}

// Close flushes all pending voice line writers and closes all open rotating file handles once.
func (s *Service) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		s.voiceMu.Lock()
		s.voiceClosed = true
		writers := s.voiceWriters
		s.voiceWriters = nil
		s.voiceMu.Unlock()

		for _, w := range writers {
			if err := w.Close(); err != nil && closeErr == nil {
				closeErr = err
			}
		}
		if s.voiceFile != nil {
			if err := s.voiceFile.Close(); err != nil && closeErr == nil {
				closeErr = err
			}
		}
		if s.playerWriter != nil {
			if err := s.playerWriter.Close(); err != nil && closeErr == nil {
				closeErr = err
			}
		}
	})
	return closeErr
}

// VoiceSidecarWriter returns an independent thread-safe, line-sanitizing io.Writer backed by the
// shared 5 MiB rotating "<logsDir>/voice-sidecar.log" handle, flushed and closed by Service.Close().
func (s *Service) VoiceSidecarWriter() io.Writer {
	s.voiceMu.Lock()
	defer s.voiceMu.Unlock()
	w := newSanitizingLineWriter(s.voiceFile)
	if s.voiceClosed {
		w.closed = true
		return w
	}
	s.voiceWriters = append(s.voiceWriters, w)
	return w
}

// RecordClientEvents validates, sanitizes, and appends a bounded batch of client diagnostic events
// to "<logsDir>/player-events.log" in slog key=value line format.
func (s *Service) RecordClientEvents(events []protocol.ClientDiagnosticEvent) (int, error) {
	if len(events) == 0 {
		return 0, fmt.Errorf("%w: events list must not be empty", ErrInvalidInput)
	}
	if len(events) > maxClientEventBatch {
		return 0, fmt.Errorf("%w: batch size %d exceeds max %d", ErrInvalidInput, len(events), maxClientEventBatch)
	}

	lines := make([]string, 0, len(events))
	now := time.Now()
	for i, ev := range events {
		eventName := sanitizeTokenField(ev.Event, maxEventRunes)
		if eventName == "" {
			return 0, fmt.Errorf("%w: event[%d] missing event name", ErrInvalidInput, i)
		}
		category := sanitizeTokenField(ev.Category, maxCategoryRunes)
		if category == "" {
			category = "player"
		}
		levelUpper := normalizeClientLevelUpper(ev.Level)
		ts := resolveEventTime(ev.TimestampMS, now)

		rawDetail := truncateRunes(ev.Detail, maxRawInputRunes)
		detail := truncateRunes(SanitizeLine(rawDetail), maxDetailRunes)

		var line strings.Builder
		line.WriteString("time=")
		line.WriteString(ts.Format(rfc3339MillisLayout))
		line.WriteString(" level=")
		line.WriteString(levelUpper)
		line.WriteString(" module=")
		line.WriteString(category)
		line.WriteString(" event=")
		line.WriteString(eventName)
		line.WriteString(" msg=")
		line.WriteString(strconv.Quote(detail))

		if len(ev.Meta) > 0 {
			keys := make([]string, 0, len(ev.Meta))
			for k := range ev.Meta {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			written := 0
			for _, rawKey := range keys {
				if written >= maxMetaKeys {
					break
				}
				safeKey := sanitizeMetaKey(rawKey)
				if safeKey == "" {
					continue
				}
				valStr := formatMetaValue(rawKey, ev.Meta[rawKey])
				line.WriteByte(' ')
				line.WriteString(safeKey)
				line.WriteByte('=')
				line.WriteString(formatLogfmtValue(valStr))
				written++
			}
		}

		lines = append(lines, SanitizeLine(line.String()))
	}

	var payload strings.Builder
	for _, l := range lines {
		payload.WriteString(l)
		payload.WriteByte('\n')
	}
	if _, err := s.playerWriter.Write([]byte(payload.String())); err != nil {
		return 0, fmt.Errorf("write player diagnostic events: %w", err)
	}
	return len(lines), nil
}

type indexedEntry struct {
	entry  protocol.DiagnosticLogEntry
	sortTS int64
	order  int
}

// Query reads the tail (up to 512 KiB per whitelisted file) of selected diagnostic log sources,
// parses and sanitizes entries, applies level and substring filters, and returns up to Limit newest matches.
func (s *Service) Query(opts QueryOptions) (protocol.DiagnosticLogsResponse, error) {
	selectedSources, err := resolveSelectedSources(opts.Source)
	if err != nil {
		return protocol.DiagnosticLogsResponse{}, err
	}
	levelFilter, err := normalizeLevelFilter(opts.Level)
	if err != nil {
		return protocol.DiagnosticLogsResponse{}, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	lowerQ := strings.ToLower(strings.TrimSpace(opts.Query))

	sourcesInfo := s.inspectSources()
	matched := make([]indexedEntry, 0, 64)
	seq := 0

	for _, spec := range selectedSources {
		for _, fspec := range spec.files {
			fullPath := filepath.Join(s.logsDir, fspec.filename)
			lines, modMS, readErr := readTailLines(fullPath, maxTailReadBytes)
			if readErr != nil || len(lines) == 0 {
				continue
			}
			parsed := make([]protocol.DiagnosticLogEntry, 0, len(lines))
			var firstTSMS int64
			for _, rawLine := range lines {
				if strings.TrimSpace(rawLine) == "" {
					continue
				}
				entry := parseLogLine(rawLine, spec.id, fspec.defaultModule)
				if firstTSMS == 0 && entry.TimestampMS > 0 {
					firstTSMS = entry.TimestampMS
				}
				parsed = append(parsed, entry)
			}
			var leadingSortTS int64
			if firstTSMS > 0 {
				leadingSortTS = firstTSMS - 1
			} else {
				leadingSortTS = modMS
			}
			lastTSMS := leadingSortTS
			for _, entry := range parsed {
				sortTS := entry.TimestampMS
				if sortTS > 0 {
					lastTSMS = sortTS
				} else {
					sortTS = lastTSMS
				}
				if !matchesLevelFilter(entry.Level, levelFilter) {
					continue
				}
				if lowerQ != "" && !matchesQuery(entry, lowerQ) {
					continue
				}
				matched = append(matched, indexedEntry{
					entry:  entry,
					sortTS: sortTS,
					order:  seq,
				})
				seq++
			}
		}
	}

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].sortTS != matched[j].sortTS {
			return matched[i].sortTS < matched[j].sortTS
		}
		return matched[i].order < matched[j].order
	})

	totalMatched := len(matched)
	truncated := false
	if len(matched) > limit {
		matched = matched[len(matched)-limit:]
		truncated = true
	}

	entries := make([]protocol.DiagnosticLogEntry, len(matched))
	for i, item := range matched {
		entries[i] = item.entry
	}

	return protocol.DiagnosticLogsResponse{
		GeneratedMS:  time.Now().UnixMilli(),
		LogsDir:      s.logsDir,
		Sources:      sourcesInfo,
		Entries:      entries,
		TotalMatched: totalMatched,
		Truncated:    truncated,
	}, nil
}

func (s *Service) inspectSources() []protocol.DiagnosticLogSourceInfo {
	out := make([]protocol.DiagnosticLogSourceInfo, 0, len(allowedSources))
	for _, spec := range allowedSources {
		info := protocol.DiagnosticLogSourceInfo{
			ID:       spec.id,
			Label:    spec.label,
			Filename: spec.filename,
		}
		for _, fspec := range spec.files {
			st, err := os.Stat(filepath.Join(s.logsDir, fspec.filename))
			if err != nil || st.IsDir() {
				continue
			}
			info.Exists = true
			info.SizeBytes += st.Size()
			if modMS := st.ModTime().UnixMilli(); modMS > info.UpdatedMS {
				info.UpdatedMS = modMS
			}
		}
		out = append(out, info)
	}
	return out
}

func resolveSelectedSources(raw string) ([]sourceSpec, error) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" || key == "all" {
		return allowedSources, nil
	}
	for _, spec := range allowedSources {
		if spec.id == key {
			return []sourceSpec{spec}, nil
		}
	}
	return nil, fmt.Errorf("%w: unknown source %q", ErrInvalidInput, raw)
}

func normalizeLevelFilter(raw string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case "", "all":
		return "all", nil
	case "warn":
		return "warn", nil
	case "error":
		return "error", nil
	default:
		return "", fmt.Errorf("%w: unknown level %q", ErrInvalidInput, raw)
	}
}

func matchesLevelFilter(entryLevel, filter string) bool {
	switch filter {
	case "error":
		return entryLevel == "error"
	case "warn":
		return entryLevel == "warn" || entryLevel == "error"
	default:
		return true
	}
}

func matchesQuery(e protocol.DiagnosticLogEntry, lowerQ string) bool {
	return strings.Contains(strings.ToLower(e.Message), lowerQ) ||
		strings.Contains(strings.ToLower(e.Module), lowerQ) ||
		strings.Contains(strings.ToLower(e.Raw), lowerQ) ||
		strings.Contains(strings.ToLower(e.Source), lowerQ) ||
		strings.Contains(strings.ToLower(e.Level), lowerQ)
}
