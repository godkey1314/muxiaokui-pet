package sensory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/provider/voice"
)

func TestErrVoiceReferenceUnavailableIsFriendlyAndActionable(t *testing.T) {
	causes := []error{
		fmt.Errorf("%w: 当前没有激活的角色包", pack.ErrPackNotFound),
		fmt.Errorf("%w: local-x", pack.ErrRefAudioMissing),
		errors.New("character pack not found: raw english sentinel"),
	}
	for _, cause := range causes {
		err := errVoiceReferenceUnavailable(cause)
		if err == nil {
			t.Fatalf("expected non-nil error for cause %v", cause)
		}
		msg := err.Error()
		for _, forbidden := range []string{"ref.wav", "character pack not found", "零样本", "微调", "干声"} {
			if strings.Contains(msg, forbidden) {
				t.Fatalf("friendly error must not leak %q: %q", forbidden, msg)
			}
		}
		if !strings.Contains(msg, "上传") || !strings.Contains(msg, "录制") {
			t.Fatalf("friendly error must tell user upload or record: %q", msg)
		}
	}
}

func TestVoiceWarmupErrorMessageMapsLowLevelFailures(t *testing.T) {
	rawTail := fmt.Errorf("本地语音推理进程启动失败：ModuleNotFoundError: No module named 'fastapi'")
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "venv not ready", err: voice.ErrSidecarVenvNotReady, want: "本地语音环境"},
		{name: "script missing", err: voice.ErrSidecarNotFound, want: "本地语音服务文件不完整"},
		{name: "timeout", err: fmt.Errorf("wait: %w", context.DeadlineExceeded), want: "启动超时"},
		{name: "raw stderr tail", err: rawTail, want: "暂时不可用"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := voiceWarmupErrorMessage(tc.err)
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("expected %q to contain %q", msg, tc.want)
			}
			for _, forbidden := range []string{"ModuleNotFoundError", "fastapi", "wait:"} {
				if strings.Contains(msg, forbidden) {
					t.Fatalf("friendly warmup error leaked raw detail %q: %q", forbidden, msg)
				}
			}
		})
	}
}
