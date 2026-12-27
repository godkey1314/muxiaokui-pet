package modelmgr

import (
	"strings"

	"muxiaokui-companion/internal/protocol"
)

type ItemKind string

const (
	KindModel   ItemKind = "model"
	KindRuntime ItemKind = "runtime"
)

type CompanionFileSpec struct {
	RelPath         string
	DownloadURL     string
	MirrorURLs      []string
	SHA256          string
	RequireChecksum bool
	SizeBytes       int64
}

type CatalogItem struct {
	ID                string
	Kind              ItemKind
	Slot              string // "llm" | "stt" | "tts" for KindModel; empty for KindRuntime
	Name              string
	Version           string
	Description       string
	SizeHintMB        int
	HardwareTag       string
	ContextWindow     int     // For Slot=="llm": safe local context window aligned with DSH compaction
	MaxTokens         int     // For Slot=="llm": single-turn reply token budget
	MinVRAMGB         float64  // For Slot=="llm": recommended minimum VRAM for smooth GPU offload
	Recommended       bool     // Highlights the default sweet-spot local LLM/TTS tier
	ModelType         string   // Optional for Slot=="tts": "base" | "custom_voice"
	Speakers          []string // Built-in speaker slots for ModelType=="custom_voice"
	DownloadURL       string
	MirrorURLs        []string // Ordered domestic direct CDN mirrors (tried before DownloadURL when useMirror=true)
	SHA256            string   // Required for runtime executables and pinned models
	RequireChecksum   bool
	RelPath           string              // Relative target file path under modelsDir (or archive under runtimeDir/_downloads)
	CompanionFiles    []CompanionFileSpec // Additional required files for multi-file local models (e.g., tokens.txt, speech_tokenizer)
	ExtractSubdir     string              // For KindRuntime zip archives: extract target subdir under runtimeDir
	StripTopFolder    bool                // Strip single wrapper directory inside zip (e.g., node-v22.18.0-win-x64/)
	ExtractOnlyPrefix string              // Optional prefix filter after stripping top folder (e.g., "bin/" for ffmpeg)
	VerifyRelBin      string              // Relative binary path under runtimeDir to verify runtime readiness
}

func DefaultModelCatalog() []CatalogItem {
	return []CatalogItem{
		{
			ID:            protocol.DefaultLLMModel4BID,
			Kind:          KindModel,
			Slot:          "llm",
			Name:          "Qwen 3.5 · 4B",
			Version:       "qwen3.5-4b-q4km",
			Description:   "轻快流畅，适合普通电脑与笔记本",
			SizeHintMB:    2614,
			HardwareTag:   "8G 显存",
			ContextWindow: 16384,
			MaxTokens:     2048,
			MinVRAMGB:     4.5,
			DownloadURL:   "https://huggingface.co/unsloth/Qwen3.5-4B-GGUF/resolve/main/Qwen3.5-4B-Q4_K_M.gguf",
			MirrorURLs: []string{
				"https://www.modelscope.cn/api/v1/models/unsloth/Qwen3.5-4B-GGUF/repo?Revision=master&FilePath=Qwen3.5-4B-Q4_K_M.gguf",
				"https://hf-mirror.com/unsloth/Qwen3.5-4B-GGUF/resolve/main/Qwen3.5-4B-Q4_K_M.gguf",
			},
			SHA256:          "00fe7986ff5f6b463e62455821146049db6f9313603938a70800d1fb69ef11a4",
			RequireChecksum: true,
			RelPath:         "llm/qwen3.5-4b/Qwen3.5-4B-Q4_K_M.gguf",
		},
		{
			ID:            protocol.DefaultLLMModel9BID,
			Kind:          KindModel,
			Slot:          "llm",
			Name:          "Qwen 3.5 · 9B",
			Version:       "qwen3.5-9b-q4km",
			Description:   "对话自然均衡，主流独显首选",
			SizeHintMB:    5417,
			HardwareTag:   "12G 显存",
			ContextWindow: 16384,
			MaxTokens:     2048,
			MinVRAMGB:     8.0,
			Recommended:   true,
			DownloadURL:   "https://huggingface.co/unsloth/Qwen3.5-9B-GGUF/resolve/main/Qwen3.5-9B-Q4_K_M.gguf",
			MirrorURLs: []string{
				"https://www.modelscope.cn/api/v1/models/unsloth/Qwen3.5-9B-GGUF/repo?Revision=master&FilePath=Qwen3.5-9B-Q4_K_M.gguf",
				"https://hf-mirror.com/unsloth/Qwen3.5-9B-GGUF/resolve/main/Qwen3.5-9B-Q4_K_M.gguf",
			},
			SHA256:          "03b74727a860a56338e042c4420bb3f04b2fec5734175f4cb9fa853daf52b7e8",
			RequireChecksum: true,
			RelPath:         "llm/qwen3.5-9b/Qwen3.5-9B-Q4_K_M.gguf",
		},
		{
			ID:            protocol.DefaultLLMModelQwen4ID,
			Kind:          KindModel,
			Slot:          "llm",
			Name:          "Qwen 4 · 35B",
			Version:       "qwen4-35b-a3b-q4km",
			Description:   "新一代高配旗舰，适合大显存主机",
			SizeHintMB:    36138,
			HardwareTag:   "24G 显存",
			ContextWindow: 32768,
			MaxTokens:     2048,
			MinVRAMGB:     22.0,
			DownloadURL:   "https://huggingface.co/AtomicChat/Qwen4-35B-A3B-GGUF/resolve/main/Qwen4-35B-A3B-AD-Q4_K_M-v2.gguf",
			MirrorURLs: []string{
				"https://www.modelscope.cn/api/v1/models/AtomicChat/Qwen4-35B-A3B-GGUF/repo?Revision=master&FilePath=Qwen4-35B-A3B-AD-Q4_K_M-v2.gguf",
				"https://hf-mirror.com/AtomicChat/Qwen4-35B-A3B-GGUF/resolve/main/Qwen4-35B-A3B-AD-Q4_K_M-v2.gguf",
			},
			SHA256:          "17bf33d82161f7e15a0a7af4586c0d70a0398245abe1c41c107815b7e0960531",
			RequireChecksum: true,
			RelPath:         "llm/qwen4-35b-a3b/Qwen4-35B-A3B-AD-Q4_K_M-v2.gguf",
		},
		{
			ID:          protocol.DefaultSTTModelID,
			Kind:        KindModel,
			Slot:        "stt",
			Name:        "SenseVoice Small (INT8)",
			Version:     "2024-07-17",
			Description: "sherpa-onnx 纯 CPU 语音识别模型（中/英/日/韩/粤），低延迟且不占显存",
			SizeHintMB:  229,
			HardwareTag: "全硬件 CPU",
			DownloadURL: "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/main/model.int8.onnx",
			MirrorURLs: []string{
				"https://www.modelscope.cn/api/v1/models/pengzhendong/sherpa-onnx-sense-voice-zh-en-ja-ko-yue/repo?Revision=master&FilePath=model.int8.onnx",
				"https://hf-mirror.com/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/main/model.int8.onnx",
			},
			SHA256:          "c71f0ce00bec95b07744e116345e33d8cbbe08cef896382cf907bf4b51a2cd51",
			RequireChecksum: true,
			RelPath:         "stt/sensevoice-small-int8/model.int8.onnx",
			CompanionFiles: []CompanionFileSpec{
				{
					RelPath:     "stt/sensevoice-small-int8/tokens.txt",
					DownloadURL: "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/main/tokens.txt",
					MirrorURLs: []string{
						"https://www.modelscope.cn/api/v1/models/pengzhendong/sherpa-onnx-sense-voice-zh-en-ja-ko-yue/repo?Revision=master&FilePath=tokens.txt",
						"https://hf-mirror.com/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/main/tokens.txt",
					},
					SHA256:          "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc",
					RequireChecksum: true,
					SizeBytes:       315894,
				},
			},
		},
		{
			ID:          protocol.DefaultTTSModelID,
			Kind:        KindModel,
			Slot:        "tts",
			ModelType:   localTTSModelTypeBase,
			Name:        "Qwen3-TTS 0.6B Base",
			Version:     "12hz-0.6b@5d839924",
			Description: "轻量高速零样本声音克隆（含 12Hz 语音编解码器），显存占用约 2.6G",
			SizeHintMB:  2401,
			HardwareTag: "AMD ROCm / CUDA / CPU",
			DownloadURL: "https://huggingface.co/Qwen/Qwen3-TTS-12Hz-0.6B-Base/resolve/5d83992436eae1d760afd27aff78a71d676296fc/model.safetensors",
			MirrorURLs: []string{
				"https://www.modelscope.cn/api/v1/models/Qwen/Qwen3-TTS-12Hz-0.6B-Base/repo?Revision=master&FilePath=model.safetensors",
				"https://hf-mirror.com/Qwen/Qwen3-TTS-12Hz-0.6B-Base/resolve/5d83992436eae1d760afd27aff78a71d676296fc/model.safetensors",
			},
			SHA256:          "180b3b10eb1c9f1b4db7806d5475bae3071c0243c299d49926bab1da3b6946f6",
			RequireChecksum: true,
			RelPath:         "tts/qwen3-tts-0.6b-base/model.safetensors",
			CompanionFiles: qwen3TTSCompanionFiles(
				"Qwen/Qwen3-TTS-12Hz-0.6B-Base",
				"5d83992436eae1d760afd27aff78a71d676296fc",
				"tts/qwen3-tts-0.6b-base/",
				"2e714c787c8edb98b05432685cddb634add2de4d4e645f653d68251ef72ba011",
			),
		},
		{
			ID:          protocol.DefaultTTSModel17BID,
			Kind:        KindModel,
			Slot:        "tts",
			ModelType:   localTTSModelTypeBase,
			Name:        "Qwen3-TTS 1.7B Base",
			Version:     "12hz-1.7b",
			Description: "高自然度大参数声音克隆，中文韵律与情感表现更真实（推荐 12G+ 独显）",
			SizeHintMB:  4334,
			HardwareTag: "AMD ROCm / CUDA (6G+ 显存)",
			Recommended: true,
			DownloadURL: "https://huggingface.co/Qwen/Qwen3-TTS-12Hz-1.7B-Base/resolve/main/model.safetensors",
			MirrorURLs: []string{
				"https://www.modelscope.cn/api/v1/models/Qwen/Qwen3-TTS-12Hz-1.7B-Base/repo?Revision=master&FilePath=model.safetensors",
				"https://hf-mirror.com/Qwen/Qwen3-TTS-12Hz-1.7B-Base/resolve/main/model.safetensors",
			},
			SHA256:          "38fc7fc51c5e776e840414b6fd443962e9411b9654888fd7913e4da643cb857c",
			RequireChecksum: true,
			RelPath:         "tts/qwen3-tts-1.7b-base/model.safetensors",
			CompanionFiles: qwen3TTSCompanionFiles(
				"Qwen/Qwen3-TTS-12Hz-1.7B-Base",
				"main",
				"tts/qwen3-tts-1.7b-base/",
				"b4f01752d15a488abde3e1ab44723ae4f4b9e68a4037257b098b3737893cc1f9",
			),
		},
		buildQwen3TTSCustomVoiceCatalogItem(
			protocol.DefaultTTSModel06BCustomVoiceID,
			"Qwen3-TTS 0.6B CustomVoice",
			"12hz-0.6b-cv",
			"轻量开源多音色直出（内置 Serena / Vivian / Ono_Anna 等 9 款音色，0 电音免参考音频），显存占用约 2.6G",
			2383,
			"AMD ROCm / CUDA / CPU",
			false,
			"Qwen/Qwen3-TTS-12Hz-0.6B-CustomVoice",
			"tts/qwen3-tts-0.6b-customvoice/",
			"bc3c7e785eb961179c25450d1acff03f839e0002f2f3a5aeb67b5735c0fa2adb",
			"81aca2b6fac304944d8acf345272d8a9a727d5fc2e2e66b222ab4729340c7455",
		),
		buildQwen3TTSCustomVoiceCatalogItem(
			protocol.DefaultTTSModel17BCustomVoiceID,
			"Qwen3-TTS 1.7B CustomVoice",
			"12hz-1.7b-cv",
			"高自然度开源多音色直出（内置 Serena / Vivian / Ono_Anna 等 9 款音色，0 电音免参考音频，推荐 8G+ 独显）",
			4311,
			"AMD ROCm / CUDA (6G+ 显存)",
			true,
			"Qwen/Qwen3-TTS-12Hz-1.7B-CustomVoice",
			"tts/qwen3-tts-1.7b-customvoice/",
			"38b1d5971bdbd982b561cccec982669a53b0537c3cf5e9bd4778ed07bb2f5137",
			"17a07f527a1c25ea30b4e023a184482a23d3e279d697b1dc81b1bde498d29cf9",
		),
	}
}

func qwen3TTSCustomVoiceSpeakers() []string {
	return []string{"serena", "vivian", "ono_anna", "sohee", "aiden", "ryan", "uncle_fu", "dylan", "eric"}
}

func buildQwen3TTSCustomVoiceCatalogItem(
	id, name, version, desc string,
	sizeHintMB int,
	hardwareTag string,
	recommended bool,
	repoName, localRoot, weightsSHA256, configSHA256 string,
) CatalogItem {
	companions := qwen3TTSCompanionFilesWithConfigSize(repoName, "main", localRoot, configSHA256, 4908)
	const cfgFile = "config.json"
	const weightsFile = "model.safetensors"
	downloadURL := strings.TrimSuffix(companions[0].DownloadURL, cfgFile) + weightsFile
	mirrors := make([]string, 0, len(companions[0].MirrorURLs))
	for _, m := range companions[0].MirrorURLs {
		mirrors = append(mirrors, strings.TrimSuffix(m, cfgFile)+weightsFile)
	}
	return CatalogItem{
		ID:              id,
		Kind:            KindModel,
		Slot:            "tts",
		ModelType:       localTTSModelTypeCustomVoice,
		Speakers:        qwen3TTSCustomVoiceSpeakers(),
		Name:            name,
		Version:         version,
		Description:     desc,
		SizeHintMB:      sizeHintMB,
		HardwareTag:     hardwareTag,
		Recommended:     recommended,
		DownloadURL:     downloadURL,
		MirrorURLs:      mirrors,
		SHA256:          weightsSHA256,
		RequireChecksum: true,
		RelPath:         localRoot + weightsFile,
		CompanionFiles:  companions,
	}
}

func qwen3TTSCompanionFiles(repoName, hfRevision, localRoot, configSHA256 string) []CompanionFileSpec {
	return qwen3TTSCompanionFilesWithConfigSize(repoName, hfRevision, localRoot, configSHA256, 4494)
}

func qwen3TTSCompanionFilesWithConfigSize(repoName, hfRevision, localRoot, configSHA256 string, configSizeBytes int64) []CompanionFileSpec {
	hfBase := "https://huggingface.co/" + repoName + "/resolve/" + hfRevision + "/"
	mirrorHF := "https://hf-mirror.com/" + repoName + "/resolve/" + hfRevision + "/"
	mirrorMS := "https://www.modelscope.cn/api/v1/models/" + repoName + "/repo?Revision=master&FilePath="
	entries := []struct {
		file      string
		sha256    string
		sizeBytes int64
	}{
		{"config.json", configSHA256, configSizeBytes},
		{"generation_config.json", "f1b90b4513f3b34c62851049e2492d7b4c5940daf1276f89c82b8ef04127f3aa", 245},
		{"preprocessor_config.json", "efdde1022ea9d76928bf7a9cd53139138f5ba2e466e837f08f6105ab1af1c119", 127},
		{"tokenizer_config.json", "dc3c31c3bdaedd5016382bb3cbe07323026775ad51f5a4fb564505992ae4a670", 7344},
		{"vocab.json", "ca10d7e9fb3ed18575dd1e277a2579c16d108e32f27439684afa0e10b1440910", 2776833},
		{"merges.txt", "599bab54075088774b1733fde865d5bd747cbcc7a547c5bc12610e874e26f5e3", 1671839},
		{"speech_tokenizer/config.json", "ee65bb901c876664ab8707c487157aa1a6ee57c65969b28fb5ec9dc211e68167", 2336},
		{"speech_tokenizer/preprocessor_config.json", "fcb3805e597e786d4067706e602f6688524640f8d3396790e2e09b5942fcbdfb", 234},
		{"speech_tokenizer/model.safetensors", "836b7b357f5ea43e889936a3709af68dfe3751881acefe4ecf0dbd30ba571258", 682293092},
	}
	out := make([]CompanionFileSpec, 0, len(entries))
	for _, e := range entries {
		out = append(out, CompanionFileSpec{
			RelPath:     localRoot + e.file,
			DownloadURL: hfBase + e.file,
			MirrorURLs: []string{
				mirrorMS + e.file,
				mirrorHF + e.file,
			},
			SHA256:          e.sha256,
			RequireChecksum: true,
			SizeBytes:       e.sizeBytes,
		})
	}
	return out
}

func DefaultRuntimeCatalog() []CatalogItem {
	return []CatalogItem{
		{
			ID:              protocol.RuntimeIDNode,
			Kind:            KindRuntime,
			Name:            "Node.js 便携隔离版",
			Version:         "v24.24.0",
			Description:     "解压至 ./.runtime/node，满足 DSH >=24.22.3 运行底线，仅供项目内隔离使用",
			SizeHintMB:      32,
			DownloadURL:     "https://nodejs.org/dist/v24.24.0/node-v24.24.0-win-x64.zip",
			MirrorURLs:      []string{"https://npmmirror.com/mirrors/node/v24.24.0/node-v24.24.0-win-x64.zip"},
			SHA256:          "97cde0e6f2bfc44422cdb37ea507ca06f257b8bd70852ee532d44684e46561fc",
			RequireChecksum: true,
			RelPath:         "_downloads/node-v24.24.0-win-x64.zip",
			ExtractSubdir:   "node",
			StripTopFolder:  true,
			VerifyRelBin:    "node/node.exe",
		},
		{
			ID:                protocol.RuntimeIDUV,
			Kind:              KindRuntime,
			Name:              "uv 便携包管理器",
			Version:           "0.13.16",
			Description:       "解压至 ./.runtime/uv，负责隔离安装便携 Python 3.12 与 Sidecar 虚拟环境",
			SizeHintMB:        16,
			DownloadURL:       "https://files.pythonhosted.org/packages/d9/5d/6318671be11b124618ba8df4369b846d0d30d64546cb684e2c0e7b4cc9a2/uv-0.13.16-py3-none-win_amd64.whl",
			MirrorURLs:        []string{"https://pypi.tuna.tsinghua.edu.cn/packages/d9/5d/6318671be11b124618ba8df4369b846d0d30d64546cb684e2c0e7b4cc9a2/uv-0.13.16-py3-none-win_amd64.whl"},
			SHA256:            "d0215260a0df8454a670ecd50b3b39296fcf1afbc798f313914bd131f4f23cff",
			RequireChecksum:   true,
			RelPath:           "_downloads/uv-0.13.16-py3-none-win_amd64.whl",
			ExtractSubdir:     "uv",
			StripTopFolder:    false,
			ExtractOnlyPrefix: "uv-0.13.16.data/scripts/",
			VerifyRelBin:      "uv/uv.exe",
		},
		{
			ID:              protocol.RuntimeIDFFmpeg,
			Kind:            KindRuntime,
			Name:            "FFmpeg 便携版",
			Version:         "b6.1.1",
			Description:     "静态便携单文件解压至 ./.runtime/bin/ffmpeg.exe，用于参考音频标准化与素材转码",
			SizeHintMB:      29,
			DownloadURL:     "https://github.com/eugeneware/ffmpeg-static/releases/download/b6.1.1/ffmpeg-win32-x64.gz",
			MirrorURLs:      []string{"https://registry.npmmirror.com/-/binary/ffmpeg-static/b6.1.1/ffmpeg-win32-x64.gz"},
			SHA256:          "8883a3dffbd0a16cf4ef95206ea05283f78908dbfb118f73c83f4951dcc06d77",
			RequireChecksum: true,
			RelPath:         "_downloads/ffmpeg-b6.1.1-win32-x64.gz",
			ExtractSubdir:   "bin",
			VerifyRelBin:    "bin/ffmpeg.exe",
		},
		{
			ID:          protocol.RuntimeIDLlama,
			Kind:        KindRuntime,
			Name:        "llama.cpp 便携推理引擎 (Vulkan)",
			Version:     "b13385",
			Description: "解压至 ./.runtime/llama，Vulkan 后端通吃 AMD/NVIDIA/Intel 显卡与 CPU，驱动本地 Qwen3.5/Qwen4 模型",
			SizeHintMB:  30,
			DownloadURL: "https://github.com/ggml-org/llama.cpp/releases/download/b13385/llama-b13385-bin-win-vulkan-x64.zip",
			// Pin an immutable ModelScope commit so master rotation never 404s; byte-for-byte SHA256 matches official GitHub Release b13385.
			MirrorURLs: []string{
				"https://www.modelscope.cn/api/v1/models/modelmoree/llama.cpp-releases/repo?Revision=acbe348111324692dabad2e1b43c371cd3d62d1d&FilePath=llama.cpp/b13385/llama-b13385-bin-win-vulkan-x64.zip",
			},
			SHA256:          "ac22c05456292832788abea7e6f904e540d4dd3051be223dee4287c86ba3916e",
			RequireChecksum: true,
			RelPath:         "_downloads/llama-b13385-bin-win-vulkan-x64.zip",
			ExtractSubdir:   "llama",
			StripTopFolder:  false,
			VerifyRelBin:    "llama/llama-server.exe",
		},
		{
			ID:              protocol.RuntimeIDSmartTurn,
			Kind:            KindRuntime,
			Name:            "Smart Turn v3.2 语义轮次组件 (CPU)",
			Version:         "v3.2-cpu",
			Description:     "8MB 纯 CPU 语义停顿判断组件，落盘至 ./.runtime/smart-turn，0 显存占用",
			SizeHintMB:      9,
			DownloadURL:     "https://huggingface.co/pipecat-ai/smart-turn-v3/resolve/main/smart-turn-v3.2-cpu.onnx",
			MirrorURLs:      []string{"https://hf-mirror.com/pipecat-ai/smart-turn-v3/resolve/main/smart-turn-v3.2-cpu.onnx"},
			SHA256:          protocol.SmartTurnModelSHA256,
			RequireChecksum: true,
			RelPath:         protocol.SmartTurnModelRelPath,
			VerifyRelBin:    protocol.SmartTurnModelRelPath,
		},
	}
}
