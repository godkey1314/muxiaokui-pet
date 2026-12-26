package diaglog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func TestSanitizeLineRedactsSecretsAndNeutralizesControlChars(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		forbid   []string
		mustHave []string
	}{
		{
			name:     "bearer and api key and url creds and query token",
			input:    "req failed Authorization: Bearer sk-live-999111 api_key=mysecretkey123 https://alice:hunter2@api.local/v1/tts?token=qtok888&ok=1",
			forbid:   []string{"sk-live-999111", "mysecretkey123", "alice:hunter2", "hunter2", "qtok888"},
			mustHave: []string{"Bearer [REDACTED]", "api_key=[REDACTED]", "https://***:***@api.local/v1/tts?token=[REDACTED]&ok=1"},
		},
		{
			name:     "json and quoted secrets",
			input:    `{"access_token": "acc-secret-77", "password": "pw-99"} secret="top_secret" passwd=abcd auth: rawauth123`,
			forbid:   []string{"acc-secret-77", "pw-99", "top_secret", "abcd", "rawauth123"},
			mustHave: []string{`"access_token": "[REDACTED]"`, `"password": "[REDACTED]"`, `secret=[REDACTED]`, `passwd=[REDACTED]`, `auth:[REDACTED]`},
		},
		{
			name:     "slog escaped json and escaped quoted secrets",
			input:    `time=2026-12-21T10:00:00+08:00 level=ERROR body="{\"api_key\":\"sk-slog-json-1\",\"token\":\"tok-slog-2\"}" err="api_key=\"sk-slog-3\""`,
			forbid:   []string{"sk-slog-json-1", "tok-slog-2", "sk-slog-3"},
			mustHave: []string{`\"api_key\":\"[REDACTED]\"`, `\"token\":\"[REDACTED]\"`, `err="api_key=[REDACTED]"`},
		},
		{
			name:     "escaped quotes inside quoted secrets",
			input:    `Authorization: Bearer "sk-\"inner\"-111" api_key="kv-\"quoted\"-222" {"secret": "json-\"nested\"-333", "ok": 1}`,
			forbid:   []string{"sk-", "inner", "111", "kv-", "quoted", "222", "json-", "nested", "333"},
			mustHave: []string{"Bearer [REDACTED]", "api_key=[REDACTED]", `"secret": "[REDACTED]"`, `"ok": 1`},
		},
		{
			name:     "newline injection and control chars stripped while preserving tab",
			input:    "hello\tworld\x00\x07\x1b[31mred\x1b[0m\r\nFAKE level=ERROR msg=injected",
			forbid:   []string{"\r", "\n", "\x00", "\x07", "\x1b"},
			mustHave: []string{"hello\tworld", "red", `\r\nFAKE level=ERROR msg=injected`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeLine(tc.input)
			for _, bad := range tc.forbid {
				if strings.Contains(got, bad) {
					t.Fatalf("SanitizeLine leaked forbidden %q in %q", bad, got)
				}
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(got, want) {
					t.Fatalf("SanitizeLine missing %q in %q", want, got)
				}
			}
		})
	}
}

func TestRotatingFileWriterRotatesToOldAndIsConcurrentSafe(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "nested", "app.log")

	// Values below 64 KiB must be clamped to 64 KiB rather than thrashing every line.
	w := NewRotatingFileWriter(logPath, 1024)
	defer func() { _ = w.Close() }()

	if w.maxBytes != minMaxFileBytes {
		t.Fatalf("expected min clamp %d, got %d", minMaxFileBytes, w.maxBytes)
	}

	// Write 90 KiB concurrently across 6 goroutines to force rotation past 64 KiB safely.
	var wg sync.WaitGroup
	line := strings.Repeat("x", 99) + "\n" // 100 bytes
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := fmt.Sprintf("g%d-%s", id, line[3:])
			for range 160 {
				if _, err := w.Write([]byte(payload)); err != nil {
					t.Errorf("concurrent Write failed: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	if err := w.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	// Closing twice must be idempotent, and writing after close must return os.ErrClosed.
	if err := w.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if _, err := w.Write([]byte("after-close\n")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("expected os.ErrClosed after Close, got %v", err)
	}

	curInfo, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("expected active log file %q to exist: %v", logPath, err)
	}
	oldInfo, err := os.Stat(logPath + ".old")
	if err != nil {
		t.Fatalf("expected rotated .old file to exist: %v", err)
	}
	if curInfo.Size() == 0 || curInfo.Size() > minMaxFileBytes {
		t.Fatalf("expected active log size in (0, %d], got %d", minMaxFileBytes, curInfo.Size())
	}
	if oldInfo.Size() == 0 || oldInfo.Size() > minMaxFileBytes {
		t.Fatalf("expected rotated .old size in (0, %d], got %d", minMaxFileBytes, oldInfo.Size())
	}
}

func TestVoiceSidecarWriterSanitizesDiskOutputIncludingSplitChunks(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)

	vw := svc.VoiceSidecarWriter()
	// Split a secret across two Write calls to ensure line buffering redacts before flushing.
	if _, err := vw.Write([]byte("2026-12-21 10:00:00,100 level=INFO module=voice Authorization: Bearer sk-split")); err != nil {
		t.Fatalf("Write part 1 failed: %v", err)
	}
	if _, err := vw.Write([]byte("-secret-999 api_key=voicekey777\n")); err != nil {
		t.Fatalf("Write part 2 failed: %v", err)
	}
	// A second VoiceSidecarWriter shares the underlying rotating file with an independent line buffer.
	vw2 := svc.VoiceSidecarWriter()
	if _, err := vw2.Write([]byte("second-stream-part1-")); err != nil {
		t.Fatalf("vw2 part1 failed: %v", err)
	}
	if _, err := vw.Write([]byte("first-stream-part1-")); err != nil {
		t.Fatalf("vw part1 failed: %v", err)
	}
	if _, err := vw2.Write([]byte("part2\n")); err != nil {
		t.Fatalf("vw2 part2 failed: %v", err)
	}
	if _, err := vw.Write([]byte("part2\n")); err != nil {
		t.Fatalf("vw part2 failed: %v", err)
	}
	// Trailing line without newline must flush cleanly on Service.Close().
	if _, err := vw.Write([]byte("final line https://u:pass999@127.0.0.1:8080/x?token=tok333")); err != nil {
		t.Fatalf("Write trailing line failed: %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("Service.Close failed: %v", err)
	}

	rawBytes, err := os.ReadFile(filepath.Join(dir, "voice-sidecar.log"))
	if err != nil {
		t.Fatalf("read voice-sidecar.log: %v", err)
	}
	content := string(rawBytes)
	for _, secret := range []string{"sk-split-secret-999", "voicekey777", "pass999", "tok333"} {
		if strings.Contains(content, secret) {
			t.Fatalf("voice-sidecar.log leaked secret %q:\n%s", secret, content)
		}
	}
	for _, want := range []string{
		"Bearer [REDACTED]",
		"api_key=[REDACTED]",
		"second-stream-part1-part2\n",
		"first-stream-part1-part2\n",
		"final line https://***:***@127.0.0.1:8080/x?token=[REDACTED]\n",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("voice-sidecar.log missing expected marker %q:\n%s", want, content)
		}
	}
}

func TestRecordClientEventsValidationSanitizationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)
	defer func() { _ = svc.Close() }()

	// Empty batch rejected.
	if _, err := svc.RecordClientEvents(nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty events, got %v", err)
	}
	// Batch > 16 rejected.
	oversized := make([]protocol.ClientDiagnosticEvent, maxClientEventBatch+1)
	for i := range oversized {
		oversized[i] = protocol.ClientDiagnosticEvent{Level: "info", Category: "voice", Event: "ping"}
	}
	if _, err := svc.RecordClientEvents(oversized); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized batch, got %v", err)
	}
	// Missing event name rejected atomically (no partial write).
	if _, err := svc.RecordClientEvents([]protocol.ClientDiagnosticEvent{
		{Level: "info", Category: "voice", Event: "valid_evt"},
		{Level: "warn", Category: "voice", Event: "   "},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing event name, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "player-events.log")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected batch must not write player-events.log, stat err=%v", err)
	}

	// Valid batch with newline injection, secrets, reserved meta keys, oversized fields, and > 12 meta keys.
	meta := map[string]any{
		"api_key":   "meta-secret-111",
		"latency":   245,
		"reason":    "autoplay\nblocked",
		"message":   "should-be-prefixed",
		"component": "audio",
		"category":  "override-attempt",
	}
	for i := range 15 {
		meta[fmt.Sprintf("extra_%02d", i)] = fmt.Sprintf("v%d", i)
	}
	tsMS := time.Date(2026, 12, 21, 10, 20, 30, 500_000_000, time.Local).UnixMilli()
	accepted, err := svc.RecordClientEvents([]protocol.ClientDiagnosticEvent{
		{
			TimestampMS: tsMS,
			Level:       "warn",
			Category:    strings.Repeat("语音分类", 12),
			Event:       "tts_fallback\nFAKE_INJECT",
			Detail:      "stream failed Bearer sk-client-999\nlevel=ERROR injected=1 " + strings.Repeat("字", 600),
			Meta:        meta,
		},
		{
			Level:    "error",
			Category: "vad",
			Event:    "barge_in_err",
			Detail:   "mic failed token=micsecret88",
		},
	})
	if err != nil {
		t.Fatalf("RecordClientEvents failed: %v", err)
	}
	if accepted != 2 {
		t.Fatalf("expected accepted=2, got %d", accepted)
	}

	rawBytes, err := os.ReadFile(filepath.Join(dir, "player-events.log"))
	if err != nil {
		t.Fatalf("read player-events.log: %v", err)
	}
	content := string(rawBytes)
	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected exactly 2 lines (no newline injection), got %d:\n%s", len(lines), content)
	}
	for _, secret := range []string{"sk-client-999", "meta-secret-111", "micsecret88"} {
		if strings.Contains(content, secret) {
			t.Fatalf("player-events.log leaked secret %q:\n%s", secret, content)
		}
	}
	if !strings.Contains(lines[0], "level=WARN") || !strings.Contains(lines[1], "level=ERROR") {
		t.Fatalf("unexpected normalized levels in lines:\n%s", content)
	}
	if strings.Contains(lines[0], "extra_14=") {
		t.Fatalf("expected meta keys capped at 12, got:\n%s", lines[0])
	}
	for _, wantKey := range []string{"meta_category=", "meta_component="} {
		if !strings.Contains(lines[0], wantKey) {
			t.Fatalf("expected reserved meta key prefixed with %q, got:\n%s", wantKey, lines[0])
		}
	}
	// Verify sanitizeMetaKey prefixes all reserved structured keys including message/component/category.
	for _, rk := range []string{"time", "level", "module", "component", "category", "event", "msg", "message", "source"} {
		if got := sanitizeMetaKey(rk); got != "meta_"+rk {
			t.Fatalf("sanitizeMetaKey(%q) = %q, want %q", rk, got, "meta_"+rk)
		}
	}

	// Verify Query reads back the persisted player events cleanly.
	resp, err := svc.Query(QueryOptions{Source: "player", Level: "warn"})
	if err != nil {
		t.Fatalf("Query player failed: %v", err)
	}
	if resp.TotalMatched != 2 || len(resp.Entries) != 2 {
		t.Fatalf("expected 2 player entries, got total=%d len=%d", resp.TotalMatched, len(resp.Entries))
	}
	if resp.Entries[0].TimestampMS != tsMS || resp.Entries[0].Level != "warn" {
		t.Fatalf("unexpected first player entry: %+v", resp.Entries[0])
	}
	if len([]rune(resp.Entries[0].Module)) > maxCategoryRunes {
		t.Fatalf("category rune length exceeded %d: %q", maxCategoryRunes, resp.Entries[0].Module)
	}
}

func TestQueryMultiSourceFilteringMergeTruncationAndValidation(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)
	defer func() { _ = svc.Close() }()

	// Empty directory must succeed cleanly with all 4 sources marked Exists=false.
	emptyResp, err := svc.Query(QueryOptions{})
	if err != nil {
		t.Fatalf("Query on empty dir failed: %v", err)
	}
	if len(emptyResp.Sources) != 4 || len(emptyResp.Entries) != 0 {
		t.Fatalf("unexpected empty Query response: sources=%d entries=%d", len(emptyResp.Sources), len(emptyResp.Entries))
	}
	for _, src := range emptyResp.Sources {
		if src.Exists {
			t.Fatalf("expected source %q Exists=false on empty dir", src.ID)
		}
	}

	// Invalid source & level must return ErrInvalidInput (prevents path traversal).
	for _, bad := range []QueryOptions{
		{Source: "../server.log"},
		{Source: "unknown"},
		{Level: "debug"},
	} {
		if _, err := svc.Query(bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %+v, got %v", bad, err)
		}
	}

	// Populate server.log, voice-sidecar.log, desktop.log, studio.log, and player-events.log.
	t1 := time.Date(2026, 12, 21, 10, 0, 1, 0, time.Local)
	t2 := time.Date(2026, 12, 21, 10, 0, 2, 0, time.Local)
	t3 := time.Date(2026, 12, 21, 10, 0, 3, 0, time.Local)
	t4 := time.Date(2026, 12, 21, 10, 0, 4, 0, time.Local)
	t5 := time.Date(2026, 12, 21, 10, 0, 5, 0, time.Local)

	mustWrite := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	mustWrite("server.log", fmt.Sprintf(
		"time=%s level=INFO module=transport msg=\"http server started\"\n"+
			"time=%s level=ERROR module=tts msg=\"upstream failed Bearer sk-server-secret\"\n",
		t1.Format(rfc3339MillisLayout),
		t4.Format(rfc3339MillisLayout),
	))
	mustWrite("voice-sidecar.log", fmt.Sprintf(
		"%s level=INFO module=voice event=tts_stream_done chars=32 audioMs=2100 stopReason=eos\n"+
			"%s WARNING: trailing silence guard triggered api_key=pysecret99\n",
		t2.Format("2006-01-02 15:04:05,000"),
		t5.Format("2006-01-02 15:04:05,000"),
	))
	mustWrite("desktop.log", fmt.Sprintf(
		"time=%s level=WARN msg=\"webview2 retry\"\n",
		t3.Format(rfc3339MillisLayout),
	))
	mustWrite("studio.log", "[ERROR] studio panel init failed\n")
	// Pin studio.log mtime between t1 and t2 so whole-file-untimestamped sort position is deterministic.
	studioMTime := t1.Add(500 * time.Millisecond)
	if err := os.Chtimes(filepath.Join(dir, "studio.log"), studioMTime, studioMTime); err != nil {
		t.Fatalf("chtimes studio.log: %v", err)
	}

	// 1. Multi-source chronological merge + secret redaction on read.
	allResp, err := svc.Query(QueryOptions{Source: "all", Level: "all"})
	if err != nil {
		t.Fatalf("Query all failed: %v", err)
	}
	if allResp.TotalMatched != 6 || len(allResp.Entries) != 6 || allResp.Truncated {
		t.Fatalf("expected 6 merged entries, got total=%d len=%d truncated=%v", allResp.TotalMatched, len(allResp.Entries), allResp.Truncated)
	}
	// Verify timestamped entries are in ascending order and untimestamped studio.log sits at its mtime (between t1 and t2).
	var prevTS int64
	studioIdx := -1
	for i, e := range allResp.Entries {
		if e.Source == "desktop" && e.Module == "studio" {
			studioIdx = i
			if e.TimestampMS != 0 {
				t.Fatalf("expected untimestamped studio.log entry to keep TimestampMS=0, got %+v", e)
			}
			continue
		}
		if e.TimestampMS < prevTS {
			t.Fatalf("timestamped entries out of chronological order at %d: prev=%d cur=%+v", i, prevTS, e)
		}
		prevTS = e.TimestampMS
	}
	if studioIdx != 1 {
		t.Fatalf("expected untimestamped studio.log sorted by mtime right after t1 (index 1), got index %d", studioIdx)
	}
	for _, e := range allResp.Entries {
		if strings.Contains(e.Message, "sk-server-secret") || strings.Contains(e.Raw, "sk-server-secret") ||
			strings.Contains(e.Message, "pysecret99") || strings.Contains(e.Raw, "pysecret99") {
			t.Fatalf("Query leaked secret in entry: %+v", e)
		}
	}

	// Verify desktop source combines desktop.log and studio.log metadata & entries.
	desktopResp, err := svc.Query(QueryOptions{Source: "desktop"})
	if err != nil {
		t.Fatalf("Query desktop failed: %v", err)
	}
	if len(desktopResp.Entries) != 2 {
		t.Fatalf("expected 2 merged desktop/studio entries, got %d", len(desktopResp.Entries))
	}
	var desktopInfo protocol.DiagnosticLogSourceInfo
	for _, sInfo := range desktopResp.Sources {
		if sInfo.ID == "desktop" {
			desktopInfo = sInfo
		}
	}
	if !desktopInfo.Exists || desktopInfo.SizeBytes <= 0 {
		t.Fatalf("expected combined desktop source info, got %+v", desktopInfo)
	}

	// 2. Level filtering: warn includes warn+error; error includes error only.
	warnResp, err := svc.Query(QueryOptions{Level: "warn"})
	if err != nil {
		t.Fatalf("Query warn failed: %v", err)
	}
	if warnResp.TotalMatched != 4 {
		t.Fatalf("expected 4 warn+error entries, got %d", warnResp.TotalMatched)
	}
	errResp, err := svc.Query(QueryOptions{Level: "error"})
	if err != nil {
		t.Fatalf("Query error failed: %v", err)
	}
	if errResp.TotalMatched != 2 {
		t.Fatalf("expected 2 error entries, got %d", errResp.TotalMatched)
	}

	// 3. Case-insensitive keyword search (and redacted secrets must not be searchable).
	searchResp, err := svc.Query(QueryOptions{Query: "TRAILING SILENCE"})
	if err != nil {
		t.Fatalf("Query search failed: %v", err)
	}
	if searchResp.TotalMatched != 1 || searchResp.Entries[0].Source != "voice" {
		t.Fatalf("expected 1 voice entry matching query, got %+v", searchResp.Entries)
	}
	secretSearchResp, err := svc.Query(QueryOptions{Query: "sk-server-secret"})
	if err != nil {
		t.Fatalf("Query secret search failed: %v", err)
	}
	if secretSearchResp.TotalMatched != 0 {
		t.Fatalf("redacted secret must not be searchable via Query, got %d matches", secretSearchResp.TotalMatched)
	}

	// 4. Limit truncation returns newest entries with Truncated=true.
	truncResp, err := svc.Query(QueryOptions{Limit: 2})
	if err != nil {
		t.Fatalf("Query limit=2 failed: %v", err)
	}
	if !truncResp.Truncated || truncResp.TotalMatched != 6 || len(truncResp.Entries) != 2 {
		t.Fatalf("expected Truncated=true total=6 len=2, got truncated=%v total=%d len=%d", truncResp.Truncated, truncResp.TotalMatched, len(truncResp.Entries))
	}
	if truncResp.Entries[1].TimestampMS != t5.UnixMilli() {
		t.Fatalf("expected newest entry t5 at tail, got %+v", truncResp.Entries[1])
	}
}

func TestQueryReadsBoundedTailWithoutPartialFirstLine(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)
	defer func() { _ = svc.Close() }()

	// Write ~620 KiB into server.log so readTailLines slices the final 512 KiB and drops the partial first line.
	var sb strings.Builder
	pad := strings.Repeat("a", 80)
	const totalLines = 5000
	for i := range totalLines {
		fmt.Fprintf(&sb, "time=2026-12-21T10:00:00.000+08:00 level=INFO module=tail msg=\"seq=%05d %s\"\n", i, pad)
	}
	if int64(sb.Len()) <= maxTailReadBytes {
		t.Fatalf("test fixture must exceed maxTailReadBytes (%d), got %d", maxTailReadBytes, sb.Len())
	}
	if err := os.WriteFile(filepath.Join(dir, "server.log"), []byte(sb.String()), 0o644); err != nil {
		t.Fatalf("write oversized server.log: %v", err)
	}

	resp, err := svc.Query(QueryOptions{Source: "server", Limit: 1000})
	if err != nil {
		t.Fatalf("Query oversized server.log failed: %v", err)
	}
	if resp.TotalMatched >= totalLines {
		t.Fatalf("expected tail slice to skip earliest lines beyond 512 KiB, got totalMatched=%d", resp.TotalMatched)
	}
	if len(resp.Entries) != 1000 || !resp.Truncated {
		t.Fatalf("expected 1000 newest entries with Truncated=true, got len=%d truncated=%v", len(resp.Entries), resp.Truncated)
	}
	if !strings.HasPrefix(resp.Entries[0].Raw, "time=2026-12-21T10:00:00.000+08:00 ") {
		t.Fatalf("expected complete first line without partial-byte corruption, got %q", resp.Entries[0].Raw)
	}
	last := resp.Entries[len(resp.Entries)-1]
	if !strings.Contains(last.Message, fmt.Sprintf("seq=%05d", totalLines-1)) {
		t.Fatalf("expected newest entry seq=%05d at end, got %+v", totalLines-1, last)
	}
}

func TestQueryUntimestampedLeadingAndWholeFileNotEvictedToEpochZero(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)
	defer func() { _ = svc.Close() }()

	tOld := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	tMid := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	tFresh := time.Date(2026, 12, 21, 11, 0, 0, 0, time.Local)

	// server.log has an older timestamped entry (09:00).
	if err := os.WriteFile(
		filepath.Join(dir, "server.log"),
		[]byte(fmt.Sprintf("time=%s level=INFO msg=\"old server boot\"\n", tOld.Format(rfc3339MillisLayout))),
		0o644,
	); err != nil {
		t.Fatalf("write server.log: %v", err)
	}
	// voice-sidecar.log starts with two untimestamped lines before its first timestamped line (10:00).
	if err := os.WriteFile(
		filepath.Join(dir, "voice-sidecar.log"),
		[]byte(fmt.Sprintf(
			"leading untimestamped banner 1\n"+
				"ERROR: leading untimestamped error 2\n"+
				"%s level=INFO module=voice msg=\"voice ready\"\n",
			tMid.Format("2006-01-02 15:04:05,000"),
		)),
		0o644,
	); err != nil {
		t.Fatalf("write voice-sidecar.log: %v", err)
	}
	// studio.log has ONLY untimestamped lines with a fresh mtime (11:00).
	studioPath := filepath.Join(dir, "studio.log")
	if err := os.WriteFile(studioPath, []byte("[ERROR] fresh studio crash without timestamp\n"), 0o644); err != nil {
		t.Fatalf("write studio.log: %v", err)
	}
	if err := os.Chtimes(studioPath, tFresh, tFresh); err != nil {
		t.Fatalf("chtimes studio.log: %v", err)
	}

	// Limit=4 must drop the 09:00 server entry, keeping the leading untimestamped voice lines (firstTSMS-1),
	// the 10:00 voice line, and the 11:00 mtime studio error in exact order.
	resp, err := svc.Query(QueryOptions{Source: "all", Limit: 4})
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if !resp.Truncated || resp.TotalMatched != 5 || len(resp.Entries) != 4 {
		t.Fatalf("expected total=5 len=4 truncated=true, got total=%d len=%d truncated=%v", resp.TotalMatched, len(resp.Entries), resp.Truncated)
	}
	wantMsgs := []string{
		"leading untimestamped banner 1",
		"leading untimestamped error 2",
		"voice ready",
		"fresh studio crash without timestamp",
	}
	for i, want := range wantMsgs {
		if !strings.Contains(resp.Entries[i].Message, want) {
			t.Fatalf("entry[%d] = %+v, want message containing %q", i, resp.Entries[i], want)
		}
	}
	if resp.Entries[0].TimestampMS != 0 || resp.Entries[1].TimestampMS != 0 || resp.Entries[3].TimestampMS != 0 {
		t.Fatalf("untimestamped entries must preserve TimestampMS=0, got %+v", resp.Entries)
	}
	if resp.Entries[2].TimestampMS != tMid.UnixMilli() {
		t.Fatalf("expected voice ready TimestampMS=%d, got %d", tMid.UnixMilli(), resp.Entries[2].TimestampMS)
	}
}

func TestParseLogLineStripsANSIBeforeTimestampLevelAndLogfmt(t *testing.T) {
	// 1. ANSI-colored leading ERROR:
	e1 := parseLogLine("\x1b[31mERROR: model load failed\x1b[0m", "voice", "")
	if e1.Level != "error" || e1.Message != "model load failed" || strings.Contains(e1.Raw, "\x1b") {
		t.Fatalf("ANSI ERROR parse failed: %+v", e1)
	}

	// 2. ANSI-colored leading timestamp + WARN:
	e2 := parseLogLine("\x1b[33m2026-12-21 12:00:00 WARN fallback to cpu\x1b[0m", "voice", "")
	wantT2 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local).UnixMilli()
	if e2.Level != "warn" || e2.TimestampMS != wantT2 || e2.Message != "fallback to cpu" {
		t.Fatalf("ANSI timestamp+WARN parse failed: %+v (want ts=%d)", e2, wantT2)
	}

	// 3. Logfmt line with Bearer secret inside double-quoted msg (plus ANSI around prefix):
	e3 := parseLogLine(
		"\x1b[36mtime=2026-12-21T12:00:01.250+08:00\x1b[0m level=ERROR module=tts msg=\"upstream Authorization: Bearer sk-quoted-secret-777 failed\" code=401",
		"server",
		"",
	)
	if e3.Level != "error" || e3.Module != "tts" || e3.TimestampMS == 0 {
		t.Fatalf("ANSI logfmt parse failed: %+v", e3)
	}
	if strings.Contains(e3.Message, "sk-quoted-secret-777") || strings.Contains(e3.Raw, "sk-quoted-secret-777") {
		t.Fatalf("Bearer secret inside quoted logfmt leaked: %+v", e3)
	}
	if !strings.Contains(e3.Message, "Bearer [REDACTED]") || !strings.Contains(e3.Message, "code=401") {
		t.Fatalf("expected redacted Bearer and preserved code=401 in Message, got %+v", e3)
	}
}

func TestExportTextIncludesHardwareVRAMSummaryAndSanitizedLogs(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)
	defer func() { _ = svc.Close() }()

	if err := os.WriteFile(
		filepath.Join(dir, "server.log"),
		[]byte("time=2026-12-21T10:30:00.000+08:00 level=ERROR module=tts msg=\"request failed Bearer sk-export-secret-999\"\n"),
		0o644,
	); err != nil {
		t.Fatalf("write server.log: %v", err)
	}

	metrics := &protocol.SystemMetricsSnapshot{
		TimestampMS:    time.Now().UnixMilli(),
		CPUPercent:     24.5,
		RAMUsedGB:      16.2,
		RAMTotalGB:     32.0,
		RAMPercent:     50.6,
		GPUName:        "AMD Radeon RX 9070 XT",
		VRAMUsedGB:     7.8,
		VRAMTotalGB:    16.0,
		VRAMPercent:    48.8,
		VRAMAvailable:  true,
		AppTotalMB:     1420.5,
		AppTotalVRAMMB: 5380.0,
		Modules: []protocol.ModuleMetricView{
			{ID: "voice", Label: "语音引擎", State: "running", MemoryMB: 980.0, VRAMMB: 5380.0},
		},
		VRAMProcesses: []protocol.GPUProcessMetricView{
			{PID: 4242, Name: "python.exe", ModuleID: "voice", ModuleLabel: "语音引擎", IsCompanion: true, VRAMMB: 5380.0},
			{PID: 1001, Name: "dwm.exe", IsCompanion: false, VRAMMB: 1120.0},
		},
	}
	env := &protocol.EnvReport{
		OS:       "windows",
		Arch:     "amd64",
		CPUName:  "AMD Ryzen 9 9950X",
		CPUCores: 16,
		RAMGB:    32.0,
		PrimaryGPU: &protocol.GPUInfo{
			Name:          "AMD Radeon RX 9070 XT",
			Vendor:        "AMD",
			VRAMGB:        16.0,
			DriverVersion: "25.3.1",
			IsDiscrete:    true,
		},
		Warnings: []string{"proxy token=warnsecret123"},
	}

	report, err := svc.ExportText(QueryOptions{Source: "all", Level: "all"}, metrics, env)
	if err != nil {
		t.Fatalf("ExportText failed: %v", err)
	}
	for _, secret := range []string{"sk-export-secret-999", "warnsecret123"} {
		if strings.Contains(report, secret) {
			t.Fatalf("ExportText leaked secret %q:\n%s", secret, report)
		}
	}
	for _, want := range []string{
		"=== AI 桌宠 运行排障报告 ===",
		"AI 桌宠合计占用: 内存 1420.5 MB | 显存 5380.0 MB",
		"AMD Ryzen 9 9950X",
		"AMD Radeon RX 9070 XT",
		"5380.0 MB",
		"PID=4242 python.exe [AI 桌宠/语音引擎]",
		"PID=1001 dwm.exe [外部进程]",
		"Bearer [REDACTED]",
		"token=[REDACTED]",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("ExportText missing %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "沐小葵") {
		t.Fatalf("ExportText must not hardcode character brand:\n%s", report)
	}
}
