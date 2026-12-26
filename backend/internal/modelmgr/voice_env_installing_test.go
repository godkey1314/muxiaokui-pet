package modelmgr

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func TestVoiceEnvInstallingTracksOnlyMatchingVoiceEnvChain(t *testing.T) {
	cases := []struct {
		name      string
		role      string
		scope     string
		otherRole string
	}{
		{name: "tts", role: "tts", scope: protocol.BootstrapScopeVoiceTts, otherRole: "stt"},
		{name: "stt", role: "stt", scope: protocol.BootstrapScopeVoiceStt, otherRole: "tts"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			seedReadyRuntimeStubs(t, filepath.Join(root, ".runtime"))
			writeVoiceRequirementsStub(t, filepath.Join(root, "sidecars", "voice"))

			started := make(chan struct{}, 1)
			release := make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
				if len(args) > 0 && args[0] == "venv" {
					select {
					case started <- struct{}{}:
					default:
					}
					<-release
					return nil, errors.New("stop after verifying installing state")
				}
				return []byte("ok"), nil
			})
			mgr := newScopedManager(t, root, runner, nil)

			if mgr.VoiceEnvInstalling(tc.role) || mgr.VoiceEnvInstalling(tc.otherRole) {
				t.Fatal("expected no voice env to be installing before bootstrap starts")
			}
			if err := mgr.StartRuntimeBootstrapWithScope(true, tc.scope); err != nil {
				t.Fatalf("StartRuntimeBootstrapWithScope(%s) failed: %v", tc.scope, err)
			}
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for voice env install command")
			}
			if !mgr.VoiceEnvInstalling(tc.role) {
				t.Fatalf("expected VoiceEnvInstalling(%q) to be true while the %s chain is installing", tc.role, tc.scope)
			}
			if mgr.VoiceEnvInstalling(tc.otherRole) {
				t.Fatalf("expected VoiceEnvInstalling(%q) to stay false while only %s chain runs", tc.otherRole, tc.scope)
			}
			if mgr.VoiceEnvInstalling("cpu") {
				t.Fatal("expected unknown role to report false instead of falling back to tts")
			}

			releaseOnce.Do(func() { close(release) })
			waitBootstrapDone(t, mgr)
			if mgr.VoiceEnvInstalling(tc.role) || mgr.VoiceEnvInstalling(tc.otherRole) {
				t.Fatal("expected VoiceEnvInstalling to return false after the chain finishes")
			}
		})
	}
}
