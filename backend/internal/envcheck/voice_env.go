package envcheck

import (
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/runtimebin"
	"muxiaokui-companion/internal/voiceplan"
)

// Role-specific voice sidecar venvs: CPU STT stays lightweight (no torch), GPU TTS carries PyTorch.
const (
	voiceSttVenvName = runtimebin.VoiceSttVenvName
	voiceTtsVenvName = runtimebin.VoiceTtsVenvName

	voiceSttEnvProbeScript = "import sherpa_onnx, onnxruntime, fastapi, uvicorn, soundfile, scipy; print('stt ready')"
	voiceTtsEnvProbeScript = "import torch, torchaudio, faster_qwen3_tts, fastapi, uvicorn, soundfile; " +
		"b = 'rocm' if getattr(torch.version, 'hip', None) else ('cuda' if torch.cuda.is_available() else 'cpu'); " +
		"print(f'torch {torch.__version__} ({b})')"
)

// findVoiceSidecarVenvCandidates returns the interpreter candidates for one role venv (preferring
// isolated .runtime/voice-venvs/ before legacy sidecars/voice/) and whether server.py exists.
func findVoiceSidecarVenvCandidates(runtimeDir, baseDir, venvName string) ([]string, bool) {
	cands, sidecarDir := runtimebin.VoiceVenvPythonCandidates(runtimeDir, baseDir, venvName)
	return cands, sidecarDir != ""
}

func voiceEnvWarnings(voiceSidecarPresent bool) []string {
	if voiceSidecarPresent {
		return nil
	}
	return []string{"未找到本地语音服务脚本 sidecars/voice/server.py，请确认发行包文件完整"}
}

const voiceSttEnvSizeHintMB = 280

// applyVoiceEnvSizeHints fills the hardware-dependent TTS env size hint after GPU detection completes.
func applyVoiceEnvSizeHints(runtimes []protocol.RuntimeComponent, primary *protocol.GPUInfo) {
	hint := voiceplan.Select(primary).EstimateInstallMB
	for i := range runtimes {
		if runtimes[i].ID == protocol.RuntimeIDVoiceTtsEnv {
			runtimes[i].SizeHintMB = hint
		}
	}
}
