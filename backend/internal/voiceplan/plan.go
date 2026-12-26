// Package voiceplan is the single source of truth for hardware-matched voice PyTorch wheels
// (torch/torchaudio spec + index URLs) and the approximate install footprint shown in the UI.
package voiceplan

import (
	"strings"

	"muxiaokui-companion/internal/protocol"
)

const (
	pytorchMirrorCU128   = "https://mirrors.nju.edu.cn/pytorch/whl/cu128"
	pytorchOfficialCU128 = "https://download.pytorch.org/whl/cu128"
	pytorchMirrorCU126   = "https://mirrors.nju.edu.cn/pytorch/whl/cu126"
	pytorchOfficialCU126 = "https://download.pytorch.org/whl/cu126"
	pytorchMirrorCPU     = "https://mirrors.nju.edu.cn/pytorch/whl/cpu"
	pytorchOfficialCPU   = "https://download.pytorch.org/whl/cpu"
	amdROCmWheelGFX120X  = "https://repo.amd.com/rocm/whl/gfx120X-all/"
	amdROCmWheelGFX110X  = "https://repo.amd.com/rocm/whl/gfx110X-all/"
)

// Plan describes the hardware-matched PyTorch wheel strategy for .runtime/voice-venvs/.venv-tts.
type Plan struct {
	Profile           string
	Label             string
	TorchSpec         string
	TorchaudioSpec    string
	MirrorIndexURL    string
	OfficialIndexURL  string
	ProxyProbeHost    string
	EstimateInstallMB int64 // approximate installed .venv-tts footprint (UI size hint)
	ProgressTargetMB  int64 // approximate .venv-tts + uv-cache growth target for progress reporting
}

// Select picks the optimal Windows Python 3.12 PyTorch wheel index for the detected GPU.
func Select(primary *protocol.GPUInfo) Plan {
	if primary != nil && primary.IsDiscrete {
		lower := strings.ToLower(strings.TrimSpace(primary.Name))
		switch strings.ToLower(strings.TrimSpace(primary.Vendor)) {
		case "nvidia":
			if isNvidiaBlackwellGPU(lower) {
				return Plan{
					Profile:           "cuda-cu128",
					Label:             "NVIDIA CUDA 12.8",
					TorchSpec:         "torch==2.9.1+cu128",
					TorchaudioSpec:    "torchaudio==2.9.1+cu128",
					MirrorIndexURL:    pytorchMirrorCU128,
					OfficialIndexURL:  pytorchOfficialCU128,
					ProxyProbeHost:    "download.pytorch.org",
					EstimateInstallMB: 4200,
					ProgressTargetMB:  10000,
				}
			}
			return Plan{
				Profile:           "cuda-cu126",
				Label:             "NVIDIA CUDA 12.6",
				TorchSpec:         "torch==2.9.1+cu126",
				TorchaudioSpec:    "torchaudio==2.9.1+cu126",
				MirrorIndexURL:    pytorchMirrorCU126,
				OfficialIndexURL:  pytorchOfficialCU126,
				ProxyProbeHost:    "download.pytorch.org",
				EstimateInstallMB: 4200,
				ProgressTargetMB:  10000,
			}
		case "amd":
			if isAMDRDNA4GPU(lower) {
				return Plan{
					Profile:           "rocm-gfx120x",
					Label:             "AMD Windows ROCm (RDNA4)",
					TorchSpec:         "torch==2.9.1+rocm7.13.0",
					TorchaudioSpec:    "torchaudio==2.9.0+rocm7.13.0",
					MirrorIndexURL:    amdROCmWheelGFX120X,
					OfficialIndexURL:  amdROCmWheelGFX120X,
					ProxyProbeHost:    "repo.amd.com",
					EstimateInstallMB: 5600,
					ProgressTargetMB:  15000,
				}
			}
			if isAMDRDNA3GPU(lower) {
				return Plan{
					Profile:           "rocm-gfx110x",
					Label:             "AMD Windows ROCm (RDNA3)",
					TorchSpec:         "torch==2.9.1+rocm7.13.0",
					TorchaudioSpec:    "torchaudio==2.9.0+rocm7.13.0",
					MirrorIndexURL:    amdROCmWheelGFX110X,
					OfficialIndexURL:  amdROCmWheelGFX110X,
					ProxyProbeHost:    "repo.amd.com",
					EstimateInstallMB: 5600,
					ProgressTargetMB:  15000,
				}
			}
		}
	}
	return Plan{
		Profile:           "cpu",
		Label:             "全硬件通用 CPU",
		TorchSpec:         "torch==2.9.1+cpu",
		TorchaudioSpec:    "torchaudio==2.9.1+cpu",
		MirrorIndexURL:    pytorchMirrorCPU,
		OfficialIndexURL:  pytorchOfficialCPU,
		ProxyProbeHost:    "download.pytorch.org",
		EstimateInstallMB: 1300,
		ProgressTargetMB:  2600,
	}
}

func isNvidiaBlackwellGPU(lowerName string) bool {
	for _, tok := range []string{"rtx 50", "rtx pro 6000", "rtx pro 5000", "rtx pro 4500", "rtx pro 4000", "blackwell", "gb200", "b200", "b100"} {
		if strings.Contains(lowerName, tok) {
			return true
		}
	}
	return false
}

func isAMDRDNA4GPU(lowerName string) bool {
	for _, tok := range []string{"rx 9070", "rx 9060", "r9700", "gfx120"} {
		if strings.Contains(lowerName, tok) {
			return true
		}
	}
	return false
}

func isAMDRDNA3GPU(lowerName string) bool {
	for _, tok := range []string{"rx 7900", "rx 7800", "rx 7700", "rx 7600", "w7900", "w7800", "w7700", "w7600", "gfx110"} {
		if strings.Contains(lowerName, tok) {
			return true
		}
	}
	return false
}
