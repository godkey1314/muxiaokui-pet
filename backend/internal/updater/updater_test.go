package updater

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/buildinfo"
	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

const testMirrorBaseURL = "https://dl.muxiaokui.test"

type memorySettings struct {
	mu   sync.Mutex
	data map[string]string
}

func (m *memorySettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[key]
	return v, ok, nil
}

func (m *memorySettings) SetSetting(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = make(map[string]string)
	}
	m.data[key] = value
	return nil
}

// newTLSTestClient routes https://dl.muxiaokui.test to an in-process httptest.NewTLSServer
// so production HTTPS-only URL validation stays completely unmodified with zero test backdoors.
func newTLSTestClient(srv *httptest.Server) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	targetAddr := srv.Listener.Addr().String()
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test-only self-signed httptest TLS server
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, targetAddr)
			},
		},
	}
}

func writeZipFixture(t *testing.T, dstPath string, files map[string]string, symlinks map[string]string) (string, int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		t.Fatalf("mkdir zip dir: %v", err)
	}
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	for name, target := range symlinks {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("zip symlink %s: %v", name, err)
		}
		if _, err := w.Write([]byte(target)); err != nil {
			t.Fatalf("zip symlink body %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}
	raw, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), int64(len(raw))
}

func TestCompareVersionsURLValidationAndIncrementalSelection(t *testing.T) {
	if CompareVersions("0.10.0", "0.2.0") <= 0 {
		t.Fatal("expected 0.10.0 > 0.2.0")
	}
	if CompareVersions("0.2.0", "0.2.0-dev") <= 0 {
		t.Fatal("expected stable 0.2.0 > 0.2.0-dev")
	}
	if CompareVersions("v0.2.0-rc.2", "0.2.0-rc.10") >= 0 {
		t.Fatal("expected rc.2 < rc.10")
	}
	if CompareVersions("v1.2.3+build9", "1.2.3") != 0 {
		t.Fatal("expected build metadata ignored in SemVer comparison")
	}
	for _, badVer := range []string{"", "01.2.3", "1.02.3", "-1.2.3", "1.2", "1.2.3-"} {
		if IsValidSemVer(badVer) {
			t.Fatalf("expected IsValidSemVer to reject %q", badVer)
		}
	}

	for _, badURL := range []string{
		"",
		"http://dl.muxiaokui.test/latest.json",
		"http://127.0.0.1:18080/latest.json",
		"http://localhost:8080/latest.json",
		"https://localhost/latest.json",
		"https://sub.localhost/latest.json",
		"https://127.0.0.1/latest.json",
		"https://[::1]/latest.json",
		"https://10.0.0.1/latest.json",
		"https://192.168.1.1/latest.json",
		"https://172.16.0.1/latest.json",
		"https://169.254.169.254/latest/meta-data",
		"https://metadata.google.internal/latest.json",
		"https://0.0.0.0/latest.json",
		"https://user:pass@dl.muxiaokui.test/latest.json",
		"file:///etc/passwd",
	} {
		if _, err := ValidateUpdateURL(badURL); err == nil {
			t.Fatalf("expected ValidateUpdateURL to reject %q", badURL)
		}
	}
	if _, err := ValidateUpdateURL("https://dl.muxiaokui.test/releases/latest.json"); err != nil {
		t.Fatalf("expected public HTTPS URL accepted: %v", err)
	}

	hWebOld := strings.Repeat("1", 64)
	hWebNew := strings.Repeat("2", 64)
	hSrvSame := strings.Repeat("3", 64)
	m := protocol.UpdateManifest{
		SchemaVersion: 1,
		Version:       "0.2.1",
		Packages: []protocol.UpdatePackage{
			{ID: "web", Kind: protocol.UpdatePackageKindWeb, URLs: []string{"https://dl.muxiaokui.test/web.zip"}, SHA256: hWebNew, SizeBytes: 1024, ContentSHA256: hWebNew},
			{ID: "server", Kind: protocol.UpdatePackageKindServer, URLs: []string{"https://dl.muxiaokui.test/server.zip"}, SHA256: hSrvSame, SizeBytes: 8192, ContentSHA256: hSrvSame},
		},
	}
	if err := ValidateManifest(&m); err != nil {
		t.Fatalf("ValidateManifest: %v", err)
	}
	// Duplicate package kind must be rejected.
	dupKind := m
	dupKind.Packages = append(append([]protocol.UpdatePackage(nil), m.Packages...), protocol.UpdatePackage{
		ID: "web-dup", Kind: protocol.UpdatePackageKindWeb, URLs: []string{"https://dl.muxiaokui.test/web2.zip"}, SHA256: hWebNew, SizeBytes: 512,
	})
	if err := ValidateManifest(&dupKind); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected duplicate kind rejected, got %v", err)
	}

	selected := SelectPackagesToDownload(m, InstalledState{
		Version: "0.2.0",
		ComponentHashes: map[string]string{
			protocol.UpdatePackageKindWeb:    hWebOld,
			protocol.UpdatePackageKindServer: hSrvSame,
		},
	})
	if len(selected) != 1 || selected[0].ID != "web" {
		t.Fatalf("expected only changed web package selected, got %+v", selected)
	}
}

func TestEd25519KeyGenSignAndVerify(t *testing.T) {
	pubB64, privB64, err := GenerateEd25519KeyPair()
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair: %v", err)
	}
	manifestPath := filepath.Join(t.TempDir(), "latest.json")
	payload := []byte(`{"schemaVersion":1,"version":"0.2.0"}`)
	if err := os.WriteFile(manifestPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	sigPath, err := SignManifestFile(manifestPath, privB64)
	if err != nil {
		t.Fatalf("SignManifestFile: %v", err)
	}
	sigRaw, err := os.ReadFile(sigPath)
	if err != nil {
		t.Fatalf("read sig: %v", err)
	}
	if err := VerifyManifestSignature(pubB64, payload, string(sigRaw)); err != nil {
		t.Fatalf("expected valid signature to pass: %v", err)
	}
	if err := VerifyManifestSignature(pubB64, append(payload, ' '), string(sigRaw)); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected tampered manifest rejected with ErrInvalidSignature, got: %v", err)
	}
}

func TestExtractVerifiedPackageAllowlistSecurityAndBudget(t *testing.T) {
	root := t.TempDir()

	validZip := filepath.Join(root, "valid.mkupdate")
	writeZipFixture(t, validZip, map[string]string{
		"update-manifest.json":         `{"schemaVersion":1,"version":"0.2.0"}`,
		"app/player-dist/index.html":   "<html>player</html>",
		"app/sidecars/voice/server.py": "# sidecar",
		"app/muxiaokui-server.exe":     "server-bin",
		petLauncherFilename:            "pet-bin",
		usageDocFilename:               "usage-doc",
	}, nil)
	stageOK := filepath.Join(root, "stage-ok")
	comps, meta, used, err := ExtractVerifiedPackageWithBudget(validZip, protocol.UpdatePackageKindFull, stageOK, MaxExtractedBytes)
	if err != nil {
		t.Fatalf("valid patch failed: %v", err)
	}
	if meta == nil || meta.Version != "0.2.0" || len(comps) != 5 || used <= 0 {
		t.Fatalf("unexpected valid extract result: comps=%v meta=%+v used=%d", comps, meta, used)
	}
	if _, err := os.Stat(filepath.Join(stageOK, "update-manifest.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("update-manifest.json must not be extracted into payload dir, err=%v", err)
	}

	// Shared byte budget enforcement across split packages.
	if _, _, _, err := ExtractVerifiedPackageWithBudget(validZip, protocol.UpdatePackageKindFull, filepath.Join(root, "tiny-budget"), 10); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("expected ErrArchiveTooLarge when exceeding remaining budget, got %v", err)
	}

	forbiddenCases := []struct {
		name     string
		files    map[string]string
		symlinks map[string]string
	}{
		{name: "user db overwrite", files: map[string]string{"data/app.db": "evil"}},
		{name: "env overwrite", files: map[string]string{".env": "SECRET=1"}},
		{name: "defaults seed overwrite", files: map[string]string{"defaults/default-bundle.zip": "seed"}},
		{name: "path traversal", files: map[string]string{"../outside.exe": "evil"}},
		{name: "raw dotdot normalized", files: map[string]string{"app/player-dist/a/../index.html": "evil"}},
		{name: "backslash path", files: map[string]string{`app\player-dist\index.html`: "evil"}},
		{name: "windows reserved name", files: map[string]string{"app/player-dist/index.html": "ok", "app/player-dist/CON.txt": "bad"}},
		{name: "trailing space segment", files: map[string]string{"app/player-dist/index.html": "ok", "app/player-dist/a.js ": "bad"}},
		{name: "case duplicate file", files: map[string]string{"app/player-dist/index.html": "a", "app/player-dist/Index.html": "b"}},
		{name: "case dir collision", files: map[string]string{"app/player-dist/index.html": "a", "app/player-dist/Sub/a.js": "1", "app/player-dist/sub/b.js": "2"}},
		{name: "file dir collision", files: map[string]string{"app/player-dist/index.html": "a", "app/player-dist/x": "1", "app/player-dist/x/y.js": "2"}},
		{name: "legacy voice venv overwrite", files: map[string]string{"app/sidecars/voice/server.py": "ok", "app/sidecars/voice/.venv-stt/Scripts/python.exe": "evil"}},
		{name: "incomplete player-dist", files: map[string]string{"app/player-dist/app.js": "console.log(1)"}},
		{name: "unknown patch meta field", files: map[string]string{"update-manifest.json": `{"schemaVersion":1,"version":"0.2.0","evil":true}`, usageDocFilename: "ok"}},
		{name: "invalid patch meta hash", files: map[string]string{"update-manifest.json": `{"schemaVersion":1,"version":"0.2.0","componentHashes":{"web":"not-sha256"}}`, usageDocFilename: "ok"}},
		{name: "symlink entry", files: map[string]string{usageDocFilename: "ok"}, symlinks: map[string]string{"app/player-dist/index.html": "/etc/passwd"}},
	}
	for _, tc := range forbiddenCases {
		badZip := filepath.Join(root, sanitizePathToken(tc.name)+".zip")
		writeZipFixture(t, badZip, tc.files, tc.symlinks)
		_, _, err := ExtractVerifiedPackage(badZip, protocol.UpdatePackageKindFull, filepath.Join(root, "bad-"+sanitizePathToken(tc.name)))
		if !errors.Is(err, ErrInvalidArchive) {
			t.Fatalf("case %q: expected ErrInvalidArchive, got %v", tc.name, err)
		}
	}
}

func TestServiceOnlineMirrorFallbackResumeFailClosedAndStateRules(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "app.db"), []byte("sqlite-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	webZipSrc := filepath.Join(root, "src-web.zip")
	webSHA, webSize := writeZipFixture(t, webZipSrc, map[string]string{
		"app/player-dist/index.html": "<html>v0.2.0</html>",
		"app/player-dist/bundle.js":  strings.Repeat("x", 8192),
	}, nil)
	webBytes, err := os.ReadFile(webZipSrc)
	if err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	var (
		badMirrorHits atomic.Int32
		sawRange206   atomic.Bool
		saw416Retry   atomic.Bool
		manifestBytes []byte
		manifestSig   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(manifestBytes)
		case "/latest.json.sig":
			_, _ = w.Write([]byte(manifestSig))
		case "/bad-mirror/web.zip":
			badMirrorHits.Add(1)
			_, _ = w.Write(bytesOfSize(int(webSize), 'B'))
		case "/good-mirror/web.zip":
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				startStr := strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-")
				if start, parseErr := strconv.Atoi(startStr); parseErr == nil && start > 0 && start < len(webBytes) {
					sawRange206.Store(true)
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(webBytes)-1, len(webBytes)))
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write(webBytes[start:])
					return
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(webBytes)
		case "/416-mirror/web.zip":
			if r.Header.Get("Range") != "" {
				saw416Retry.Store(true)
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(webBytes)
		case "/eof-mirror/web.zip":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(webBytes[:len(webBytes)/2])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Mirror fallback test: bad-mirror is listed FIRST and must fall back to good-mirror.
	manifestObj := protocol.UpdateManifest{
		SchemaVersion: 1,
		Version:       "0.2.0",
		Channel:       "release",
		Changelog:     "test release",
		Packages: []protocol.UpdatePackage{
			{
				ID:            "web",
				Kind:          protocol.UpdatePackageKindWeb,
				URLs:          []string{testMirrorBaseURL + "/bad-mirror/web.zip", testMirrorBaseURL + "/good-mirror/web.zip"},
				SHA256:        webSHA,
				SizeBytes:     webSize,
				ContentSHA256: strings.Repeat("a", 64),
			},
		},
	}
	manifestBytes, err = json.Marshal(manifestObj)
	if err != nil {
		t.Fatal(err)
	}
	manifestSig = SignManifestBytes(priv, manifestBytes)

	// 2. Fail-closed without public key: Check is read-only (CanAutoDownload=false) and StartDownload returns ErrInvalidSignature.
	curInfo := buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release", OS: "windows", Arch: "amd64"}
	unsignedSvc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         rtDir,
		DataDir:            dataDir,
		DefaultManifestURL: testMirrorBaseURL + "/latest.json",
		CurrentInfo:        &curInfo,
		Settings:           &memorySettings{},
		HTTPClient:         newTLSTestClient(srv),
	})
	defer unsignedSvc.Shutdown()
	stUnsigned, err := unsignedSvc.Check(ctx, "")
	if err != nil || stUnsigned.Available == nil || stUnsigned.Available.SignatureVerified || stUnsigned.Available.CanAutoDownload {
		t.Fatalf("expected unsigned check read-only with CanAutoDownload=false, got st=%+v err=%v", stUnsigned, err)
	}
	if err := unsignedSvc.StartDownload(); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected StartDownload fail-closed without signature, got %v", err)
	}

	// 3. Config persistence honors explicitly saved empty manifestUrl and rejects invalid channel.
	settings := &memorySettings{}
	var (
		backupCalled   atomic.Bool
		updaterStarted atomic.Bool
		shutdownCalled atomic.Bool
		launchedPlan   string
	)
	svc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         rtDir,
		DataDir:            dataDir,
		DefaultManifestURL: testMirrorBaseURL + "/latest.json",
		PublicKeyBase64:    pubB64,
		CurrentInfo:        &curInfo,
		Settings:           settings,
		HTTPClient:         newTLSTestClient(srv),
		BackupDB: func(_ context.Context, dstPath string) error {
			backupCalled.Store(true)
			if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
				return err
			}
			return os.WriteFile(dstPath, []byte("backup-sqlite"), 0o600)
		},
		StartUpdater: func(_ string, args []string, _ string) error {
			updaterStarted.Store(true)
			if len(args) == 2 && args[0] == "--apply-update" {
				launchedPlan = args[1]
			}
			return nil
		},
		RequestShutdown: func() { shutdownCalled.Store(true) },
	})
	defer svc.Shutdown()

	if _, err := svc.SaveConfig(ctx, protocol.UpdateConfig{ManifestURL: "", Channel: "release", AutoCheck: false}); err != nil {
		t.Fatalf("SaveConfig empty manifestUrl failed: %v", err)
	}
	if gotCfg := svc.Status(ctx).Config; gotCfg.ManifestURL != "" {
		t.Fatalf("expected saved empty manifestUrl preserved, got %q", gotCfg.ManifestURL)
	}
	if _, err := svc.SaveConfig(ctx, protocol.UpdateConfig{Channel: "bad channel/!@#"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected invalid channel rejected, got %v", err)
	}
	if _, err := svc.SaveConfig(ctx, protocol.UpdateConfig{ManifestURL: testMirrorBaseURL + "/latest.json", Channel: "release", AutoCheck: true}); err != nil {
		t.Fatal(err)
	}

	// 4. Signed Check + mirror fallback download + Apply.
	st, err := svc.Check(ctx, "")
	if err != nil || !st.HasUpdate || st.Available == nil || !st.Available.SignatureVerified || !st.Available.CanAutoDownload {
		t.Fatalf("unexpected signed Check status: %+v err=%v", st, err)
	}
	if err := svc.StartDownload(); err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.Status(ctx)
		if cur.State == protocol.UpdateStateStaged {
			break
		}
		if cur.State == protocol.UpdateStateError {
			t.Fatalf("download entered error state: %s", cur.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if badMirrorHits.Load() == 0 {
		t.Fatal("expected bad-mirror attempted first before falling back to good-mirror")
	}
	if _, err := svc.Apply(ctx, protocol.UpdateApplyRequest{RelaunchMode: "invalid-mode"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected invalid relaunchMode rejected, got %v", err)
	}
	if _, err := svc.Apply(ctx, protocol.UpdateApplyRequest{RelaunchMode: "player"}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if !backupCalled.Load() || !updaterStarted.Load() || launchedPlan == "" {
		t.Fatalf("expected backupDB + StartUpdater called, backup=%v started=%v plan=%q", backupCalled.Load(), updaterStarted.Load(), launchedPlan)
	}
	time.Sleep(450 * time.Millisecond)
	if !shutdownCalled.Load() {
		t.Fatal("expected RequestShutdown triggered after Apply grace delay")
	}

	// 5. Direct PackageDownloader tests: Premature EOF keeps .part & resumes via 206; HTTP 416 clears .part & retries.
	dl := NewPackageDownloader(newTLSTestClient(srv), nil)
	eofDst := filepath.Join(root, "eof-test", "web.zip")
	if err := os.MkdirAll(filepath.Dir(eofDst), 0o755); err != nil {
		t.Fatal(err)
	}
	err = dl.downloadSingleResumable(ctx, testMirrorBaseURL+"/eof-mirror/web.zip", eofDst, webSize, webSHA, func(int64) {})
	if !errors.Is(err, ErrDownloadFailed) || errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected premature EOF to return ErrDownloadFailed (not ErrChecksumMismatch), got %v", err)
	}
	partInfo, statErr := os.Stat(eofDst + ".part")
	if statErr != nil || partInfo.Size() != int64(len(webBytes)/2) {
		t.Fatalf("expected .part preserved at half size after premature EOF, statErr=%v info=%v", statErr, partInfo)
	}
	if err := dl.downloadSingleResumable(ctx, testMirrorBaseURL+"/good-mirror/web.zip", eofDst, webSize, webSHA, func(int64) {}); err != nil {
		t.Fatalf("expected resume from preserved .part to succeed: %v", err)
	}
	if !sawRange206.Load() {
		t.Fatal("expected HTTP 206 Range resume from preserved .part")
	}

	// HTTP 416 handling: seed partial .part -> server replies 416 -> client deletes .part and retries full GET.
	r416Dst := filepath.Join(root, "r416-test", "web.zip")
	if err := os.MkdirAll(filepath.Dir(r416Dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r416Dst+".part", webBytes[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := dl.downloadSingleResumable(ctx, testMirrorBaseURL+"/416-mirror/web.zip", r416Dst, webSize, webSHA, func(int64) {}); err != nil {
		t.Fatalf("expected HTTP 416 recovery to succeed: %v", err)
	}
	if !saw416Retry.Load() {
		t.Fatal("expected 416 branch triggered")
	}
}

func TestServiceWebOnlyVersionAntiLoopConcurrencyAndCancel(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")

	// Simulate web-only 0.2.0 update already applied while server.exe binaryVersion stays 0.1.0.
	if err := saveInstalledStateAfterApply(rtDir, "0.2.0", []string{TargetPlayerDist}, map[string]string{
		protocol.UpdatePackageKindWeb: strings.Repeat("c", 64),
	}); err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	gate := make(chan struct{})
	var manifestBytes []byte
	var manifestSig string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow-latest.json":
			<-gate
			_, _ = w.Write(manifestBytes)
		case "/slow-latest.json.sig":
			_, _ = w.Write([]byte(manifestSig))
		case "/slow-pkg.zip":
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	manifestObj := protocol.UpdateManifest{
		SchemaVersion: 1,
		Version:       "0.2.0",
		Channel:       "release",
		Packages: []protocol.UpdatePackage{{
			ID: "web", Kind: protocol.UpdatePackageKindWeb,
			URLs: []string{testMirrorBaseURL + "/slow-pkg.zip"}, SHA256: strings.Repeat("d", 64), SizeBytes: 1024,
		}},
	}
	manifestBytes, _ = json.Marshal(manifestObj)
	manifestSig = SignManifestBytes(priv, manifestBytes)

	curInfo := buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"}
	svc := NewService(Config{
		BaseDir: root, RuntimeDir: rtDir, DataDir: filepath.Join(root, "data"),
		DefaultManifestURL: testMirrorBaseURL + "/slow-latest.json",
		PublicKeyBase64:    pubB64,
		CurrentInfo:        &curInfo,
		HTTPClient:         newTLSTestClient(srv),
	})
	defer svc.Shutdown()

	// Concurrent Check must fail with ErrBusy while first Check is active.
	doneFirst := make(chan protocol.UpdateStatus, 1)
	go func() {
		st, _ := svc.Check(ctx, "")
		doneFirst <- st
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if svc.Status(ctx).State == protocol.UpdateStateChecking {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := svc.Check(ctx, ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected concurrent Check rejected with ErrBusy, got %v", err)
	}
	close(gate)
	st := <-doneFirst
	if st.HasUpdate || st.CurrentVersion != "0.2.0" || st.BinaryVersion != "0.1.0" {
		t.Fatalf("expected web-only effective version 0.2.0 to prevent re-update loop, got %+v", st)
	}

	// CancelDownload test with newer 0.3.0 manifest.
	manifestObj.Version = "0.3.0"
	manifestBytes, _ = json.Marshal(manifestObj)
	manifestSig = SignManifestBytes(priv, manifestBytes)
	if _, err := svc.Check(ctx, ""); err != nil {
		t.Fatalf("Check 0.3.0: %v", err)
	}
	if err := svc.StartDownload(); err != nil {
		t.Fatalf("StartDownload 0.3.0: %v", err)
	}
	if !svc.CancelDownload() {
		t.Fatal("expected CancelDownload to return true while downloading")
	}
	waitDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDeadline) {
		if svc.Status(ctx).State == protocol.UpdateStateAvailable {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := svc.Status(ctx).State; got != protocol.UpdateStateAvailable {
		t.Fatalf("expected state to return to available after cancel, got %q", got)
	}

	// Local patch without componentHashes must clear stale hashes for touched kinds.
	if err := saveInstalledStateAfterApply(rtDir, "local-patch", []string{TargetPlayerDist}, nil); err != nil {
		t.Fatal(err)
	}
	if got := loadInstalledState(rtDir); got.ComponentHashes[protocol.UpdatePackageKindWeb] != "" {
		t.Fatalf("expected stale web hash cleared after local patch without hashes, got %+v", got)
	}

	// MinCompatibleVersion guard: current binary 0.1.0 < minCompatibleVersion 0.2.5 must require manual reinstall.
	manifestObj.Version = "0.4.0"
	manifestObj.MinCompatibleVersion = "0.2.5"
	manifestBytes, _ = json.Marshal(manifestObj)
	manifestSig = SignManifestBytes(priv, manifestBytes)
	stIncompat, err := svc.Check(ctx, "")
	if err != nil || stIncompat.Available == nil || !stIncompat.Available.RequiresManualReinst || stIncompat.Available.CanAutoDownload {
		t.Fatalf("expected RequiresManualReinst=true & CanAutoDownload=false, got st=%+v err=%v", stIncompat, err)
	}
	if err := svc.StartDownload(); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected StartDownload rejected when below minCompatibleVersion, got %v", err)
	}
}

func TestApplyPlanValidationSuccessRollbackAndPreservedSentinel(t *testing.T) {
	ctx := context.Background()

	seedInstall := func(t *testing.T, baseDir, rtDir string) (string, string, ApplyPlanSpec) {
		t.Helper()
		write := func(p, body string) {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write(filepath.Join(baseDir, petLauncherFilename), "old-pet-exe")
		write(filepath.Join(baseDir, "app", "muxiaokui-server.exe"), "old-server-exe")
		write(filepath.Join(baseDir, "app", "player-dist", "index.html"), "old-player")
		write(filepath.Join(baseDir, "app", "sidecars", "voice", "server.py"), "old-sidecar")
		write(filepath.Join(baseDir, "app", "sidecars", "voice", "Foo.py"), "old-upper-case")
		write(filepath.Join(baseDir, "app", "sidecars", "voice", "removed_old.py"), "should-be-cleaned")
		write(filepath.Join(baseDir, "app", "sidecars", "voice", ".venv-stt", "keep.txt"), "precious-venv")
		write(filepath.Join(baseDir, "data", "app.db"), "db-v1-good")
		write(filepath.Join(baseDir, ".dsh-home", "memory.json"), "user-memory")
		write(filepath.Join(baseDir, "models", "tts", "model.bin"), "big-model")
		// Seed downloads/0.2.0 to verify automatic cleanup on success.
		write(filepath.Join(rtDir, "updates", "downloads", "0.2.0", "web.zip"), "cached-zip")

		stageDir := filepath.Join(rtDir, "updates", "staged", "v0.2.0")
		payloadDir := filepath.Join(stageDir, "payload")
		write(filepath.Join(payloadDir, petLauncherFilename), "new-pet-exe")
		write(filepath.Join(payloadDir, "app", "muxiaokui-server.exe"), "new-server-exe")
		write(filepath.Join(payloadDir, "app", "player-dist", "index.html"), "new-player")
		write(filepath.Join(payloadDir, "app", "sidecars", "voice", "server.py"), "new-sidecar")
		write(filepath.Join(payloadDir, "app", "sidecars", "voice", "foo.py"), "new-lower-case")

		backupDir := filepath.Join(rtDir, "update-backup", "0.1.0-test")
		dbBackup := filepath.Join(backupDir, "data", "app.db")
		write(dbBackup, "db-v1-good")

		plan := ApplyPlanSpec{
			SchemaVersion:    1,
			FromVersion:      "0.1.0",
			TargetVersion:    "0.2.0",
			Source:           "online",
			BaseDir:          baseDir,
			RuntimeDir:       rtDir,
			BackupDir:        backupDir,
			StagedDir:        stageDir,
			StagedPayloadDir: payloadDir,
			DBPath:           filepath.Join(baseDir, "data", "app.db"),
			DBBackupPath:     dbBackup,
			Components:       []string{TargetPetLauncher, TargetServerBinary, TargetPlayerDist, TargetVoiceSidecar},
			ComponentHashes:  map[string]string{protocol.UpdatePackageKindWeb: strings.Repeat("b", 64)},
			CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		}
		planPath := filepath.Join(stageDir, "plan.json")
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(planPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return planPath, dbBackup, plan
	}

	t.Run("plan validation rejects tampered paths and unauthorized relaunch bins", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		planPath, _, validPlan := seedInstall(t, root, rtDir)

		badCases := []struct {
			name   string
			mutate func(*ApplyPlanSpec)
			path   string
		}{
			{name: "plan outside stagedDir", mutate: func(*ApplyPlanSpec) {}, path: filepath.Join(root, "evil-plan.json")},
			{name: "backup outside update-backup", mutate: func(p *ApplyPlanSpec) { p.BackupDir = filepath.Join(root, "outside-backup") }},
			{name: "db outside baseDir", mutate: func(p *ApplyPlanSpec) { p.DBPath = filepath.Join(filepath.Dir(root), "other.db") }},
			{name: "unauthorized relaunch bin", mutate: func(p *ApplyPlanSpec) { p.RelaunchBins = []string{`C:\Windows\System32\cmd.exe`} }},
		}
		for _, tc := range badCases {
			p := validPlan
			tc.mutate(&p)
			target := planPath
			if tc.path != "" {
				target = tc.path
			}
			raw, _ := json.Marshal(p)
			if err := os.WriteFile(target, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := ApplyPlan(ctx, target, ApplyOptions{}); !errors.Is(err, ErrApplyFailed) {
				t.Fatalf("case %q: expected ErrApplyFailed, got %v", tc.name, err)
			}
		}
	})

	t.Run("success swaps program files, writes updater.log, and cleans download cache", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		planPath, _, _ := seedInstall(t, root, rtDir)

		var relaunched []string
		err := ApplyPlan(ctx, planPath, ApplyOptions{
			WaitPID: func(context.Context, int, time.Duration) bool { return true },
			CloseApps: func(context.Context, string, time.Duration) []string {
				return []string{filepath.Join(root, petLauncherFilename)}
			},
			HealthCheck: func(context.Context, string) error { return nil },
			LaunchApp: func(exe, _ string) error {
				relaunched = append(relaunched, exe)
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ApplyPlan success path failed: %v", err)
		}

		assertFileText(t, filepath.Join(root, petLauncherFilename), "new-pet-exe")
		assertFileText(t, filepath.Join(root, "app", "muxiaokui-server.exe"), "new-server-exe")
		assertFileText(t, filepath.Join(root, "app", "player-dist", "index.html"), "new-player")
		assertFileText(t, filepath.Join(root, "app", "sidecars", "voice", "server.py"), "new-sidecar")
		if _, err := os.Stat(filepath.Join(root, "app", "sidecars", "voice", "removed_old.py")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected removed_old.py removed on sidecar update, err=%v", err)
		}
		assertFileText(t, filepath.Join(root, "app", "sidecars", "voice", ".venv-stt", "keep.txt"), "precious-venv")
		assertFileText(t, filepath.Join(root, ".dsh-home", "memory.json"), "user-memory")
		assertFileText(t, filepath.Join(root, "models", "tts", "model.bin"), "big-model")
		assertFileText(t, filepath.Join(root, "data", "app.db"), "db-v1-good")
		if _, err := os.Stat(filepath.Join(rtDir, "updates", "downloads", "0.2.0")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected downloads/0.2.0 cleaned after apply success, err=%v", err)
		}
		if info, err := os.Stat(filepath.Join(rtDir, "logs", "updater.log")); err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty updater.log written, err=%v info=%v", err, info)
		}
		if len(relaunched) != 1 || relaunched[0] != filepath.Join(root, petLauncherFilename) {
			t.Fatalf("expected closed launcher relaunched, got %v", relaunched)
		}
		last := loadLastResult(rtDir)
		if last == nil || last.Status != "succeeded" || last.RolledBack {
			t.Fatalf("unexpected last-result.json: %+v", last)
		}
	})

	t.Run("failed health check cleans lingering server and rolls back files and DB", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		planPath, _, _ := seedInstall(t, root, rtDir)

		var cleanupCalled atomic.Bool
		err := ApplyPlan(ctx, planPath, ApplyOptions{
			WaitPID:   func(context.Context, int, time.Duration) bool { return true },
			CloseApps: func(context.Context, string, time.Duration) []string { return nil },
			CleanupServer: func(context.Context, string, string) {
				cleanupCalled.Store(true)
			},
			HealthCheck: func(_ context.Context, baseDir string) error {
				_ = os.WriteFile(filepath.Join(baseDir, "data", "app.db"), []byte("corrupted-v2-db"), 0o600)
				_ = os.WriteFile(filepath.Join(baseDir, "data", "app.db-wal"), []byte("stale-wal"), 0o600)
				return errors.New("simulated --check-runtime crash")
			},
			LaunchApp: func(string, string) error { return nil },
		})
		if !errors.Is(err, ErrApplyFailed) {
			t.Fatalf("expected ErrApplyFailed on failed health check, got %v", err)
		}
		if !cleanupCalled.Load() {
			t.Fatal("expected CleanupServer invoked before rolling back failed health check")
		}

		assertFileText(t, filepath.Join(root, petLauncherFilename), "old-pet-exe")
		assertFileText(t, filepath.Join(root, "app", "muxiaokui-server.exe"), "old-server-exe")
		assertFileText(t, filepath.Join(root, "app", "player-dist", "index.html"), "old-player")
		assertFileText(t, filepath.Join(root, "app", "sidecars", "voice", "server.py"), "old-sidecar")
		assertFileText(t, filepath.Join(root, "app", "sidecars", "voice", "Foo.py"), "old-upper-case")
		assertFileText(t, filepath.Join(root, "app", "sidecars", "voice", "removed_old.py"), "should-be-cleaned")
		assertFileText(t, filepath.Join(root, "app", "sidecars", "voice", ".venv-stt", "keep.txt"), "precious-venv")
		assertFileText(t, filepath.Join(root, "data", "app.db"), "db-v1-good")
		if _, err := os.Stat(filepath.Join(root, "data", "app.db-wal")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected stale app.db-wal cleaned during DB rollback, err=%v", err)
		}
	})

	t.Run("mid-swap failure rolls back swapped program files without overwriting untouched DB", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		planPath, _, plan := seedInstall(t, root, rtDir)
		// Write fresher live DB content after backup was taken; mid-swap failure must NOT overwrite it with older backup.
		if err := os.WriteFile(filepath.Join(root, "data", "app.db"), []byte("db-live-newer-untouched"), 0o600); err != nil {
			t.Fatal(err)
		}

		err := ApplyPlan(ctx, planPath, ApplyOptions{
			WaitPID: func(context.Context, int, time.Duration) bool { return true },
			CloseApps: func(context.Context, string, time.Duration) []string {
				// Remove second staged component AFTER validateApplyPlan passes to trigger deterministic mid-swap failure.
				_ = os.Remove(filepath.Join(plan.StagedPayloadDir, "app", "muxiaokui-server.exe"))
				return nil
			},
			HealthCheck: func(context.Context, string) error {
				t.Fatal("HealthCheck must not run when swap fails")
				return nil
			},
			LaunchApp: func(string, string) error { return nil },
		})
		if !errors.Is(err, ErrApplyFailed) {
			t.Fatalf("expected ErrApplyFailed on mid-swap failure, got %v", err)
		}
		assertFileText(t, filepath.Join(root, petLauncherFilename), "old-pet-exe")
		assertFileText(t, filepath.Join(root, "app", "muxiaokui-server.exe"), "old-server-exe")
		assertFileText(t, filepath.Join(root, "data", "app.db"), "db-live-newer-untouched")
	})

	t.Run("incomplete rollback marks backup directory with .preserve-backup sentinel", func(t *testing.T) {
		root := t.TempDir()
		rtDir := filepath.Join(root, ".runtime")
		planPath, dbBackup, plan := seedInstall(t, root, rtDir)

		err := ApplyPlan(ctx, planPath, ApplyOptions{
			WaitPID:   func(context.Context, int, time.Duration) bool { return true },
			CloseApps: func(context.Context, string, time.Duration) []string { return nil },
			HealthCheck: func(context.Context, string) error {
				// Remove DB backup to force DB rollback failure and verify .preserve-backup sentinel is written.
				_ = os.Remove(dbBackup)
				return errors.New("simulated crash")
			},
			LaunchApp: func(string, string) error { return nil },
		})
		if !errors.Is(err, ErrApplyFailed) {
			t.Fatalf("expected ErrApplyFailed, got %v", err)
		}
		if !fsutil.IsDirPreserved(plan.BackupDir) {
			t.Fatalf("expected backup dir %s marked preserved on rollback anomaly", plan.BackupDir)
		}
		// Pruning with keep=0 must still preserve marked backup dir.
		pruneOldBackups(filepath.Join(rtDir, "update-backup"), 0)
		if _, err := os.Stat(plan.BackupDir); err != nil {
			t.Fatalf("expected preserved backup dir kept after pruneOldBackups, err=%v", err)
		}
	})
}

func TestCleanChildRuntimeEnvStripsBackendOverrides(t *testing.T) {
	in := []string{
		"PATH=C:\\Windows\\System32",
		"MUXIAOKUI_LEASE_MODE=1",
		"DATA_DIR=D:\\custom",
		"SERVER_ADDR=127.0.0.1:19999",
		"RUNTIME_DIR=D:\\rt",
		"USERPROFILE=C:\\Users\\demo",
	}
	got := CleanChildRuntimeEnv(in)
	joined := strings.Join(got, ";")
	for _, stripped := range []string{"MUXIAOKUI_LEASE_MODE", "DATA_DIR", "SERVER_ADDR", "RUNTIME_DIR"} {
		if strings.Contains(joined, stripped) {
			t.Fatalf("expected %s stripped from child env, got %v", stripped, got)
		}
	}
	if !strings.Contains(joined, "PATH=C:\\Windows\\System32") || !strings.Contains(joined, "USERPROFILE=C:\\Users\\demo") {
		t.Fatalf("expected standard OS env vars preserved, got %v", got)
	}
}

func TestUpdateRoutingTransportAllowsLoopbackProxyAndBlocksDirectSSRF(t *testing.T) {
	ctx := context.Background()
	dialer := &net.Dialer{Timeout: 2 * time.Second}

	// 1. Direct dialer rejects loopback, private, and CGNAT IPs (DNS Rebinding SSRF guard).
	for _, blockedAddr := range []string{"127.0.0.1:443", "10.0.0.1:443", "100.64.0.1:443", "[::1]:443"} {
		if _, err := dialValidatedPublicAddr(ctx, dialer, "tcp", blockedAddr); err == nil {
			t.Fatalf("expected direct dialer to reject %q", blockedAddr)
		}
	}

	// 2. Explicit local loopback proxy (like Clash/V2Ray on 127.0.0.1) MUST be allowed to connect
	//    for public HTTPS update targets while still rejecting forbidden target URLs.
	var sawConnectTarget atomic.Value
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			sawConnectTarget.Store(r.Host)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		http.Error(w, "unexpected non-connect", http.StatusBadRequest)
	}))
	defer proxySrv.Close()

	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	rt := newUpdateRoutingTransport(func(*http.Request) (*url.URL, error) {
		return proxyURL, nil
	})
	client := &http.Client{Transport: rt, Timeout: 5 * time.Second}

	// Valid public HTTPS target must reach the local loopback proxy without being blocked by validateRemoteIP.
	_, reqErr := client.Get("https://dl.muxiaokui.test/releases/latest.json")
	if reqErr == nil {
		t.Fatal("expected proxy 502 error after CONNECT handshake")
	}
	if gotTarget, _ := sawConnectTarget.Load().(string); gotTarget != "dl.muxiaokui.test:443" {
		t.Fatalf("expected request routed through local loopback proxy to dl.muxiaokui.test:443, got target=%q err=%v", gotTarget, reqErr)
	}

	// Even with a proxy configured, forbidden target URLs (e.g. loopback/HTTP) must still be rejected upfront.
	if _, err := client.Get("https://127.0.0.1/latest.json"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected forbidden target URL rejected even with proxy, got %v", err)
	}
}

func TestSafeErrorSummaryPreservesHTTPSAndStripsLocalPaths(t *testing.T) {
	if got := safeErrorSummary(fmt.Errorf("%w: 仅支持 https:// 更新地址", ErrInvalidConfig), "fallback"); got != "仅支持 https:// 更新地址" {
		t.Fatalf("expected https:// message preserved, got %q", got)
	}
	for _, leaked := range []string{
		`apply failed: open C:\Users\demo\plan.json: denied`,
		`apply failed: open D:/secret/plan.json: denied`,
		`apply failed: open \\filesrv\share\a.zip: denied`,
	} {
		if got := safeErrorSummary(errors.New(leaked), "安全兜底"); got != "安全兜底" {
			t.Fatalf("expected local path %q stripped to fallback, got %q", leaked, got)
		}
	}
}

func TestCancelledContextNeverCommitsStagedOnExtractionBoundary(t *testing.T) {
	root := t.TempDir()
	zipPath := filepath.Join(root, "web.zip")
	sha, size := writeZipFixture(t, zipPath, map[string]string{"app/player-dist/index.html": "<html>ok</html>"}, nil)
	dlDir := filepath.Join(root, "dl")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(zipPath)
	if err := os.WriteFile(filepath.Join(dlDir, "web.zip"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	dl := NewPackageDownloader(nil, nil)
	_, err := dl.DownloadAndStage(cancelledCtx, []protocol.UpdatePackage{{
		ID: "web", Kind: protocol.UpdatePackageKindWeb, URLs: []string{"https://dl.muxiaokui.test/web.zip"}, SHA256: sha, SizeBytes: size,
	}}, dlDir, filepath.Join(root, "payload"), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on pre-cancelled DownloadAndStage, got %v", err)
	}

	svc := NewService(Config{BaseDir: root, RuntimeDir: filepath.Join(root, ".runtime"), DataDir: filepath.Join(root, "data")})
	defer svc.Shutdown()
	stageDir, _, err := svc.stateStore.PrepareFreshStageDir("cancel-check")
	if err != nil {
		t.Fatal(err)
	}
	if ok := svc.commitStaged(cancelledCtx, 0, stageDir, &protocol.UpdateStagedInfo{TargetVersion: "0.2.0"}, &ApplyPlanSpec{StagedDir: stageDir}); ok {
		t.Fatal("expected commitStaged to refuse committing when ctx is already cancelled")
	}
	if _, statErr := os.Stat(stageDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected rejected stageDir cleaned up, statErr=%v", statErr)
	}
}

func TestDualSourceCheckFallbackAndAutoCheckUpgrade(t *testing.T) {
	pub, priv, err := GenerateEd25519KeyPair()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	zipPath := filepath.Join(root, "web.zip")
	sha, size := writeZipFixture(t, zipPath, map[string]string{"app/player-dist/index.html": "<html>v0.2</html>"}, nil)

	manifest := protocol.UpdateManifest{
		SchemaVersion: 1,
		Version:       "0.2.0",
		Channel:       "release",
		Packages: []protocol.UpdatePackage{{
			ID: "web", Kind: protocol.UpdatePackageKindWeb,
			URLs: []string{testMirrorBaseURL + "/web.zip"}, SHA256: sha, SizeBytes: size,
		}},
	}
	manifestBytes, _ := json.Marshal(manifest)
	manifestFile := filepath.Join(root, "fallback-latest.json")
	if err := os.WriteFile(manifestFile, manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	sigPath, err := SignManifestFile(manifestFile, priv)
	if err != nil {
		t.Fatal(err)
	}
	sigBytes, err := os.ReadFile(sigPath)
	if err != nil {
		t.Fatal(err)
	}
	sig := string(sigBytes)

	var primaryHits, fallbackHits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/primary/latest.json":
			primaryHits++
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		case "/fallback/latest.json":
			fallbackHits++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(manifestBytes)
		case "/fallback/latest.json.sig":
			_, _ = w.Write([]byte(sig))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Verify dev build saving autoCheck=false without a default source does NOT block future release default source.
	memSettings := &memorySettings{}
	devSvc := NewService(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		DataDir:    filepath.Join(root, "data"),
		Settings:   memSettings,
	})
	defer devSvc.Shutdown()
	if devSvc.Status(context.Background()).HasUpdateSource {
		t.Fatal("expected HasUpdateSource=false when neither primary nor fallback configured")
	}
	if _, err := devSvc.SaveConfig(context.Background(), protocol.UpdateConfig{AutoCheck: false, Channel: "release"}); err != nil {
		t.Fatalf("dev SaveConfig failed: %v", err)
	}

	releaseSvc := NewService(Config{
		BaseDir:             root,
		RuntimeDir:          filepath.Join(root, ".runtime"),
		DataDir:             filepath.Join(root, "data"),
		DefaultManifestURL:  testMirrorBaseURL + "/primary/latest.json",
		FallbackManifestURL: testMirrorBaseURL + "/fallback/latest.json",
		PublicKeyBase64:     pub,
		CurrentInfo:         &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
		Settings:            memSettings,
		HTTPClient:          newTLSTestClient(srv),
	})
	defer releaseSvc.Shutdown()

	stBefore := releaseSvc.Status(context.Background())
	if !stBefore.HasUpdateSource {
		t.Fatal("expected HasUpdateSource=true on release build after dev autoCheck save")
	}
	if stBefore.Config.AutoCheck {
		t.Fatal("expected persisted autoCheck=false preserved after upgrade to release build")
	}
	stAfter, err := releaseSvc.Check(context.Background(), "")
	if err != nil {
		t.Fatalf("expected automatic fallback to succeed, got %v", err)
	}
	if primaryHits != 1 || fallbackHits != 1 {
		t.Fatalf("expected primaryHits=1 fallbackHits=1, got %d/%d", primaryHits, fallbackHits)
	}
	if !stAfter.HasUpdate || stAfter.Available == nil || stAfter.Available.Version != "0.2.0" || !stAfter.Available.SignatureVerified {
		t.Fatalf("unexpected fallback check status: %+v", stAfter)
	}
}

func TestDualSourceEdgeCasesClearPinningInvalidSourceAndAutoCheck(t *testing.T) {
	pub, priv, err := GenerateEd25519KeyPair()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	zipPath := filepath.Join(root, "web.zip")
	sha, size := writeZipFixture(t, zipPath, map[string]string{"app/player-dist/index.html": "<html>v0.3</html>"}, nil)

	manifest := protocol.UpdateManifest{
		SchemaVersion: 1,
		Version:       "0.3.0",
		Channel:       "release",
		Packages: []protocol.UpdatePackage{{
			ID: "web", Kind: protocol.UpdatePackageKindWeb,
			URLs: []string{testMirrorBaseURL + "/web.zip"}, SHA256: sha, SizeBytes: size,
		}},
	}
	manifestBytes, _ := json.Marshal(manifest)
	manifestFile := filepath.Join(root, "latest.json")
	if err := os.WriteFile(manifestFile, manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	sigPath, err := SignManifestFile(manifestFile, priv)
	if err != nil {
		t.Fatal(err)
	}
	sigRaw, err := os.ReadFile(sigPath)
	if err != nil {
		t.Fatal(err)
	}
	validSig := string(sigRaw)

	var (
		slowPrimaryHits atomic.Int32
		fallbackHits    atomic.Int32
		v2PrimaryHits   atomic.Int32
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/timeout/latest.json":
			slowPrimaryHits.Add(1)
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		case "/badsig/latest.json":
			_, _ = w.Write(manifestBytes)
		case "/badsig/latest.json.sig":
			_, _ = w.Write([]byte("invalid-signature-payload"))
		case "/err502/latest.json":
			http.Error(w, "down", http.StatusBadGateway)
		case "/v1/latest.json":
			http.Error(w, "old v1 endpoint", http.StatusGone)
		case "/v2/latest.json":
			v2PrimaryHits.Add(1)
			_, _ = w.Write(manifestBytes)
		case "/v2/latest.json.sig":
			_, _ = w.Write([]byte(validSig))
		case "/good/latest.json":
			fallbackHits.Add(1)
			_, _ = w.Write(manifestBytes)
		case "/good/latest.json.sig":
			_, _ = w.Write([]byte(validSig))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dl := NewPackageDownloader(newTLSTestClient(srv), nil)

	// 1. Primary per-source timeout falls back cleanly to valid secondary source.
	m, sigOK, err := dl.FetchAndVerifyManifestFromSources(
		context.Background(),
		[]string{testMirrorBaseURL + "/timeout/latest.json", testMirrorBaseURL + "/good/latest.json"},
		pub,
		80*time.Millisecond,
	)
	if err != nil || !sigOK || m.Version != "0.3.0" || slowPrimaryHits.Load() != 1 || fallbackHits.Load() != 1 {
		t.Fatalf("expected timeout fallback to succeed, m=%+v sigOK=%v err=%v primary=%d fallback=%d", m, sigOK, err, slowPrimaryHits.Load(), fallbackHits.Load())
	}

	// 2. Parent ctx cancel stops immediately without hitting secondary & Service.Check does NOT stick in UpdateStateError.
	fallbackHits.Store(0)
	parentCtx, cancelParent := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancelParent()
	}()
	cancelSvc := NewService(Config{
		BaseDir:             root,
		RuntimeDir:          filepath.Join(root, ".rt-cancel"),
		DataDir:             filepath.Join(root, "data"),
		DefaultManifestURL:  testMirrorBaseURL + "/timeout/latest.json",
		FallbackManifestURL: testMirrorBaseURL + "/good/latest.json",
		PublicKeyBase64:     pub,
		CurrentInfo:         &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
		HTTPClient:          newTLSTestClient(srv),
	})
	defer cancelSvc.Shutdown()
	stCancel, cancelErr := cancelSvc.Check(parentCtx, "")
	if !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected context.Canceled from canceled Check, got %v", cancelErr)
	}
	if fallbackHits.Load() != 0 {
		t.Fatalf("parent ctx cancel must not contact secondary source, got fallbackHits=%d", fallbackHits.Load())
	}
	if stCancel.State == protocol.UpdateStateError || stCancel.Error != "" {
		t.Fatalf("canceled Check must not pollute UpdateStateError, got state=%q err=%q", stCancel.State, stCancel.Error)
	}

	// 3. Primary invalid signature falls back to valid signed secondary (succeeds),
	//    and primary invalid signature + secondary 502 preserves ErrInvalidSignature.
	m2, sigOK2, err := dl.FetchAndVerifyManifestFromSources(
		context.Background(),
		[]string{testMirrorBaseURL + "/badsig/latest.json", testMirrorBaseURL + "/good/latest.json"},
		pub,
		2*time.Second,
	)
	if err != nil || !sigOK2 || m2.Version != "0.3.0" {
		t.Fatalf("expected bad-sig primary to fall back to valid secondary, got m=%+v sigOK=%v err=%v", m2, sigOK2, err)
	}
	_, _, err = dl.FetchAndVerifyManifestFromSources(
		context.Background(),
		[]string{testMirrorBaseURL + "/badsig/latest.json", testMirrorBaseURL + "/err502/latest.json"},
		pub,
		2*time.Second,
	)
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected primary ErrInvalidSignature preserved when secondary fails with 502, got %v", err)
	}

	// 4. Both sources failing propagates ErrCheckFailed.
	_, _, err = dl.FetchAndVerifyManifestFromSources(
		context.Background(),
		[]string{testMirrorBaseURL + "/err502/latest.json", testMirrorBaseURL + "/err502/latest.json"},
		pub,
		2*time.Second,
	)
	if !errors.Is(err, ErrCheckFailed) {
		t.Fatalf("expected ErrCheckFailed when both sources fail, got %v", err)
	}

	// 5. Toggling autoCheck on release v0.1 does NOT pin v0.1 DefaultManifestURL in SQLite when upgrading to v0.2.
	sharedSettings := &memorySettings{}
	v1Svc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         filepath.Join(root, ".rt-pin"),
		DataDir:            filepath.Join(root, "data"),
		DefaultManifestURL: testMirrorBaseURL + "/v1/latest.json",
		PublicKeyBase64:    pub,
		CurrentInfo:        &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
		Settings:           sharedSettings,
		HTTPClient:         newTLSTestClient(srv),
	})
	defer v1Svc.Shutdown()
	v1Cfg := v1Svc.Status(context.Background()).Config
	v1Cfg.AutoCheck = false
	if _, err := v1Svc.SaveConfig(context.Background(), v1Cfg); err != nil {
		t.Fatalf("v1 SaveConfig failed: %v", err)
	}

	v2Svc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         filepath.Join(root, ".rt-pin"),
		DataDir:            filepath.Join(root, "data"),
		DefaultManifestURL: testMirrorBaseURL + "/v2/latest.json",
		PublicKeyBase64:    pub,
		CurrentInfo:        &buildinfo.Info{Version: "0.2.0", Commit: "def", Channel: "release"},
		Settings:           sharedSettings,
		HTTPClient:         newTLSTestClient(srv),
	})
	defer v2Svc.Shutdown()
	if got := v2Svc.Status(context.Background()).Config; got.ManifestURL != testMirrorBaseURL+"/v2/latest.json" || got.AutoCheck {
		t.Fatalf("expected v2 build default URL unpinned & autoCheck=false preserved, got %+v", got)
	}
	if _, err := v2Svc.Check(context.Background(), ""); err != nil || v2PrimaryHits.Load() != 1 {
		t.Fatalf("expected v2 Check to hit new v2 URL, err=%v v2Hits=%d", err, v2PrimaryHits.Load())
	}

	// 6. Explicit clear blocks BOTH primary and fallback (and also works for fallback-only builds).
	clearSettings := &memorySettings{}
	clearSvc := NewService(Config{
		BaseDir:             root,
		RuntimeDir:          filepath.Join(root, ".rt-clear"),
		DataDir:             filepath.Join(root, "data"),
		DefaultManifestURL:  testMirrorBaseURL + "/v2/latest.json",
		FallbackManifestURL: testMirrorBaseURL + "/good/latest.json",
		Settings:            clearSettings,
		HTTPClient:          newTLSTestClient(srv),
	})
	defer clearSvc.Shutdown()
	if _, err := clearSvc.SaveConfig(context.Background(), protocol.UpdateConfig{ManifestURL: "", Channel: "release", AutoCheck: false}); err != nil {
		t.Fatal(err)
	}
	if clearSvc.Status(context.Background()).HasUpdateSource {
		t.Fatal("expected explicit clear to disable both primary and fallback (HasUpdateSource=false)")
	}
	if _, err := clearSvc.Check(context.Background(), ""); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected Check after explicit clear to fail with ErrInvalidConfig, got %v", err)
	}

	fallbackOnlySettings := &memorySettings{}
	fallbackOnlySvc := NewService(Config{
		BaseDir:             root,
		RuntimeDir:          filepath.Join(root, ".rt-fbclear"),
		DataDir:             filepath.Join(root, "data"),
		FallbackManifestURL: testMirrorBaseURL + "/good/latest.json",
		Settings:            fallbackOnlySettings,
		HTTPClient:          newTLSTestClient(srv),
	})
	defer fallbackOnlySvc.Shutdown()
	if _, err := fallbackOnlySvc.SaveConfig(context.Background(), protocol.UpdateConfig{ManifestURL: "", Channel: "release", AutoCheck: false}); err != nil {
		t.Fatal(err)
	}
	if fallbackOnlySvc.Status(context.Background()).HasUpdateSource {
		t.Fatal("expected explicit clear on fallback-only build to set HasUpdateSource=false")
	}

	// 7. Invalid fallback URL is skipped with warning while valid primary succeeds; both invalid => HasUpdateSource=false.
	partialInvalidSvc := NewService(Config{
		BaseDir:             root,
		RuntimeDir:          filepath.Join(root, ".rt-inv"),
		DataDir:             filepath.Join(root, "data"),
		DefaultManifestURL:  testMirrorBaseURL + "/v2/latest.json",
		FallbackManifestURL: "http://insecure.example/latest.json",
		PublicKeyBase64:     pub,
		CurrentInfo:         &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
		HTTPClient:          newTLSTestClient(srv),
	})
	defer partialInvalidSvc.Shutdown()
	if !partialInvalidSvc.Status(context.Background()).HasUpdateSource {
		t.Fatal("expected HasUpdateSource=true when primary is valid and fallback is invalid")
	}
	if st, err := partialInvalidSvc.Check(context.Background(), ""); err != nil || !st.HasUpdate {
		t.Fatalf("expected Check to ignore invalid fallback and use valid primary, st=%+v err=%v", st, err)
	}

	allInvalidSvc := NewService(Config{
		BaseDir:             root,
		RuntimeDir:          filepath.Join(root, ".rt-allinv"),
		DataDir:             filepath.Join(root, "data"),
		DefaultManifestURL:  "http://bad-primary.test/latest.json",
		FallbackManifestURL: "https://127.0.0.1/latest.json",
		HTTPClient:          newTLSTestClient(srv),
	})
	defer allInvalidSvc.Shutdown()
	if allInvalidSvc.Status(context.Background()).HasUpdateSource {
		t.Fatal("expected HasUpdateSource=false when all configured URLs are invalid")
	}

	// 7b. Clearing when all built-in URLs are invalid must NOT set ManifestCleared and lock out future valid upgrades.
	brokenEnvSettings := &memorySettings{}
	brokenEnvSvc := NewService(Config{
		BaseDir:             root,
		RuntimeDir:          filepath.Join(root, ".rt-brokenenv"),
		DataDir:             filepath.Join(root, "data"),
		DefaultManifestURL:  "http://bad-primary.test/latest.json",
		FallbackManifestURL: "https://127.0.0.1/latest.json",
		Settings:            brokenEnvSettings,
		HTTPClient:          newTLSTestClient(srv),
	})
	if _, err := brokenEnvSvc.SaveConfig(context.Background(), protocol.UpdateConfig{ManifestURL: "", Channel: "release", AutoCheck: false}); err != nil {
		t.Fatal(err)
	}
	brokenEnvSvc.Shutdown()
	recoveredSvc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         filepath.Join(root, ".rt-brokenenv"),
		DataDir:            filepath.Join(root, "data"),
		DefaultManifestURL: testMirrorBaseURL + "/good/latest.json",
		Settings:           brokenEnvSettings,
		HTTPClient:         newTLSTestClient(srv),
	})
	defer recoveredSvc.Shutdown()
	if !recoveredSvc.Status(context.Background()).HasUpdateSource {
		t.Fatal("expected future build with valid source not locked out by prior clear on invalid built-in URLs")
	}

	// 7c. Partial PatchConfig({AutoCheck: false}) on fallback-only AND invalid-primary+valid-fallback builds
	//     must preserve HasUpdateSource=true and keep fallback Check() working (never trigger ManifestCleared).
	falseVal := false
	for _, tc := range []struct {
		name    string
		primary string
	}{
		{name: "fallback-only", primary: ""},
		{name: "invalid-primary-valid-fallback", primary: "http://insecure.test/latest.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &memorySettings{}
			fbSvc := NewService(Config{
				BaseDir:             root,
				RuntimeDir:          filepath.Join(root, ".rt-patch-"+tc.name),
				DataDir:             filepath.Join(root, "data"),
				DefaultManifestURL:  tc.primary,
				FallbackManifestURL: testMirrorBaseURL + "/good/latest.json",
				PublicKeyBase64:     pub,
				CurrentInfo:         &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
				Settings:            st,
				HTTPClient:          newTLSTestClient(srv),
			})
			defer fbSvc.Shutdown()
			saved, err := fbSvc.PatchConfig(context.Background(), protocol.UpdateConfigPatch{AutoCheck: &falseVal})
			if err != nil {
				t.Fatalf("PatchConfig autoCheck=false failed: %v", err)
			}
			if saved.AutoCheck {
				t.Fatal("expected saved.AutoCheck=false")
			}
			cur := fbSvc.Status(context.Background())
			if !cur.HasUpdateSource || cur.Config.AutoCheck {
				t.Fatalf("expected HasUpdateSource=true & AutoCheck=false after partial patch, got %+v", cur)
			}
			chk, err := fbSvc.Check(context.Background(), "")
			if err != nil || !chk.HasUpdate || chk.Available == nil || chk.Available.Version != "0.3.0" {
				t.Fatalf("expected fallback Check to succeed after partial autoCheck toggle, chk=%+v err=%v", chk, err)
			}
		})
	}

	// 8. StartAutoCheck: runs silently when autoCheck=true, does nothing when autoCheck=false, and stays idle on offline error.
	autoOnSvc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         filepath.Join(root, ".rt-autoon"),
		DataDir:            filepath.Join(root, "data"),
		DefaultManifestURL: testMirrorBaseURL + "/good/latest.json",
		PublicKeyBase64:    pub,
		AutoCheckDelay:     25 * time.Millisecond,
		AutoCheckInterval:  time.Hour,
		CurrentInfo:        &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
		Settings:           &memorySettings{},
		HTTPClient:         newTLSTestClient(srv),
	})
	autoCtx, autoCancel := context.WithCancel(context.Background())
	defer autoCancel()
	autoOnSvc.StartAutoCheck(autoCtx)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if autoOnSvc.Status(context.Background()).State == protocol.UpdateStateAvailable {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := autoOnSvc.Status(context.Background()); got.State != protocol.UpdateStateAvailable || !got.HasUpdate {
		t.Fatalf("expected StartAutoCheck to discover update when autoCheck=true, got %+v", got)
	}
	autoOnSvc.Shutdown()

	autoOfflineSvc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         filepath.Join(root, ".rt-autooff"),
		DataDir:            filepath.Join(root, "data"),
		DefaultManifestURL: testMirrorBaseURL + "/err502/latest.json",
		AutoCheckDelay:     20 * time.Millisecond,
		AutoCheckInterval:  time.Hour,
		CurrentInfo:        &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
		Settings:           &memorySettings{},
		HTTPClient:         newTLSTestClient(srv),
	})
	autoOfflineSvc.StartAutoCheck(autoCtx)
	time.Sleep(100 * time.Millisecond)
	if got := autoOfflineSvc.Status(context.Background()); got.State != protocol.UpdateStateIdle || got.Error != "" {
		t.Fatalf("expected failed silent auto-check to stay idle without red error state, got state=%q err=%q", got.State, got.Error)
	}
	autoOfflineSvc.Shutdown()

	disabledSettings := &memorySettings{}
	fallbackHits.Store(0)
	autoDisabledSvc := NewService(Config{
		BaseDir:            root,
		RuntimeDir:         filepath.Join(root, ".rt-autodis"),
		DataDir:            filepath.Join(root, "data"),
		DefaultManifestURL: testMirrorBaseURL + "/good/latest.json",
		AutoCheckDelay:     20 * time.Millisecond,
		AutoCheckInterval:  time.Hour,
		CurrentInfo:        &buildinfo.Info{Version: "0.1.0", Commit: "abc", Channel: "release"},
		Settings:           disabledSettings,
		HTTPClient:         newTLSTestClient(srv),
	})
	if _, err := autoDisabledSvc.SaveConfig(context.Background(), protocol.UpdateConfig{
		ManifestURL: testMirrorBaseURL + "/good/latest.json",
		Channel:     "release",
		AutoCheck:   false,
	}); err != nil {
		t.Fatal(err)
	}
	autoDisabledSvc.StartAutoCheck(autoCtx)
	time.Sleep(100 * time.Millisecond)
	if fallbackHits.Load() != 0 {
		t.Fatalf("expected zero network hits when autoCheck=false, got %d", fallbackHits.Load())
	}
	autoDisabledSvc.Shutdown()
}

func assertFileText(t *testing.T, p, want string) {
	t.Helper()
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	if string(raw) != want {
		t.Fatalf("file %s content=%q, want %q", p, string(raw), want)
	}
}

func bytesOfSize(n int, b byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
