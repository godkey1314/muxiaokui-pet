package voice

import (
	"context"
	"errors"

	"muxiaokui-companion/internal/runtimebin"
)

// FriendlyError maps low-level sidecar failures to short user-facing status text.
// Raw stderr tails remain available to logs and internal callers via attempt.err.
func FriendlyError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrSidecarVenvNotReady):
		return "本地语音环境还没装好，请到「模型与环境」对应页面安装"
	case errors.Is(err, ErrSidecarNotFound):
		return "本地语音服务文件不完整，请检查安装包是否完整"
	case errors.Is(err, context.DeadlineExceeded):
		return "本地语音服务启动超时，请稍后重试"
	default:
		return "本地语音服务启动失败，请检查本地语音环境或稍后重试"
	}
}

// sidecarVenvDirName picks the role-specific virtualenv: CPU STT stays lightweight, TTS needs the GPU venv.
func sidecarVenvDirName(role string) string {
	if role == "cpu" {
		return runtimebin.VoiceSttVenvName
	}
	return runtimebin.VoiceTtsVenvName
}

func findSidecarPython(runtimeDir, baseDir, role string) string {
	py, _ := runtimebin.FindVoiceVenvPython(runtimeDir, baseDir, sidecarVenvDirName(role))
	return py
}
