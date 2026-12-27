package modelmgr

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"muxiaokui-companion/internal/protocol"
)

func createModelmgrTestJunction(t *testing.T, targetDir, linkDir string) {
	t.Helper()
	if err := os.Symlink(targetDir, linkDir); err == nil {
		return
	} else if runtime.GOOS != "windows" {
		t.Fatalf("os.Symlink(%q, %q) failed: %v", targetDir, linkDir, err)
	}
	out, err := exec.Command("cmd", "/c", "mklink", "/J", linkDir, targetDir).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J %q %q failed: %v (%s)", linkDir, targetDir, err, strings.TrimSpace(string(out)))
	}
}

func TestVoiceTtsInstallPrunesJunctionAndRetriesCopyModeOnError448(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	writeVoiceRequirementsStub(t, filepath.Join(root, "sidecars", "voice"))

	uvBin := filepath.Join(rtDir, "uv", "uv.exe")
	realPyDir := filepath.Join(rtDir, "python", "cpython-3.12.16-windows-x86_64-none")
	realPyBin := filepath.Join(realPyDir, "python.exe")
	junctionDir := filepath.Join(rtDir, "python", "cpython-3.12-windows-x86_64-none")
	for _, p := range []string{uvBin, realPyBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	createModelmgrTestJunction(t, realPyDir, junctionDir)

	var mu sync.Mutex
	var venvPythonArg string
	var pipAttempts int
	var copyModeSeen bool

	runner := &stubBootstrapRunner{fn: func(_ context.Context, env []string, _, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "venv" {
			// By the time `uv venv` runs, the untrusted minor-version junction must already be gone.
			if _, lstatErr := os.Lstat(junctionDir); !os.IsNotExist(lstatErr) {
				return []byte("error: untrusted mount point (os error 448)"), errors.New("exit status 2")
			}
			for i := 0; i+1 < len(args); i++ {
				if args[i] == "--python" {
					mu.Lock()
					venvPythonArg = args[i+1]
					mu.Unlock()
				}
			}
			venvDir := args[len(args)-1]
			if err := fakeCreateVenv(t, venvDir); err != nil {
				return nil, err
			}
			return []byte("created venv"), nil
		}
		if len(args) > 0 && args[0] == "pip" {
			mu.Lock()
			pipAttempts++
			attempt := pipAttempts
			joined := strings.Join(args, " ")
			hasCopyArg := strings.Contains(joined, "--link-mode copy")
			hasCopyEnv := false
			for _, kv := range env {
				if kv == "UV_LINK_MODE=copy" {
					hasCopyEnv = true
				}
			}
			if hasCopyArg && hasCopyEnv {
				copyModeSeen = true
			}
			mu.Unlock()
			if attempt == 1 {
				return []byte("error: 无法遍历该路径，因为它包含不受信任的装入点。 (os error 448)"), errors.New("exit status 2")
			}
			return []byte("installed"), nil
		}
		if len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "faster_qwen3_tts") {
			return []byte("torch 2.9.1+rocm (rocm)\n"), nil
		}
		return []byte("Python 3.12.16\n"), nil
	}}

	mgr := newScopedManager(t, root, runner, nil)
	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeVoiceTts); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(voice-tts) failed: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled {
		t.Fatalf("expected voice-tts install to recover from error 448, got %+v", res)
	}

	mu.Lock()
	gotPy := venvPythonArg
	gotCopy := copyModeSeen
	gotAttempts := pipAttempts
	mu.Unlock()

	if gotPy != realPyBin {
		t.Fatalf("expected uv venv --python to use physical dir %q, got %q", realPyBin, gotPy)
	}
	if !gotCopy || gotAttempts != 2 {
		t.Fatalf("expected pip install to retry immediately with --link-mode copy + UV_LINK_MODE=copy (attempts=%d copy=%v)", gotAttempts, gotCopy)
	}
}

func TestBootstrapPythonSalvagesPhysicalInstallWhenUvJunctionHitsError448(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	writeVoiceRequirementsStub(t, filepath.Join(root, "sidecars", "voice"))

	uvBin := filepath.Join(rtDir, "uv", "uv.exe")
	if err := os.MkdirAll(filepath.Dir(uvBin), 0o755); err != nil {
		t.Fatalf("mkdir uv: %v", err)
	}
	if err := os.WriteFile(uvBin, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write uv: %v", err)
	}

	var uvInstallCalls atomic.Int32
	realPyDir := filepath.Join(rtDir, "python", "cpython-3.12.16-windows-x86_64-none")
	realPyBin := filepath.Join(realPyDir, "python.exe")
	junctionDir := filepath.Join(rtDir, "python", "cpython-3.12-windows-x86_64-none")

	runner := &stubBootstrapRunner{fn: func(_ context.Context, _ []string, _, name string, args ...string) ([]byte, error) {
		if len(args) >= 2 && args[0] == "python" && args[1] == "install" {
			uvInstallCalls.Add(1)
			if err := os.MkdirAll(realPyDir, 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(realPyBin, []byte("stub"), 0o755); err != nil {
				return nil, err
			}
			createModelmgrTestJunction(t, realPyDir, junctionDir)
			return []byte("error: Failed to install cpython-3.12.16: 无法遍历该路径，因为它包含不受信任的装入点。 (os error 448)"), errors.New("exit status 2")
		}
		if name == realPyBin && len(args) >= 2 && args[0] == "-c" {
			return []byte("3.12.16\n"), nil
		}
		if len(args) > 0 && args[0] == "venv" {
			if err := fakeCreateVenv(t, args[len(args)-1]); err != nil {
				return nil, err
			}
			return []byte("created venv"), nil
		}
		if len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx") {
			return []byte("sherpa-onnx ready\n"), nil
		}
		return []byte("ok\n"), nil
	}}

	mgr := newScopedManager(t, root, runner, nil)
	if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeVoiceStt); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(voice-stt) failed: %v", err)
	}
	res := waitBootstrapDone(t, mgr)
	if res.Error != "" || res.Cancelled {
		t.Fatalf("expected Python 3.12 salvage to succeed without error, got %+v", res)
	}
	if got := uvInstallCalls.Load(); got != 1 {
		t.Fatalf("expected physical python salvaged on 1st mirror attempt without wiping pyDir, got %d uv install calls", got)
	}
	if _, err := os.Lstat(junctionDir); !os.IsNotExist(err) {
		t.Fatalf("expected junction %q pruned after salvage, lstat err=%v", junctionDir, err)
	}
	pyIdx := runtimeStepIndex(protocol.RuntimeIDPython)
	if pyIdx < 0 || res.Steps[pyIdx].Status != "done" {
		t.Fatalf("expected python step status done, got %+v", res.Steps[pyIdx])
	}
}
