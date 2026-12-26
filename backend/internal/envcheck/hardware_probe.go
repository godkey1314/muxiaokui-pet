package envcheck

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

type windowsHardwarePayload struct {
	CPUName      string          `json:"cpuName"`
	RAMBytes     float64         `json:"ramBytes"`
	GPUs         json.RawMessage `json:"gpus"`
	RegGPUMemory json.RawMessage `json:"regGpuMemory"`
}

type wmiGPU struct {
	Name          string  `json:"Name"`
	AdapterRAM    float64 `json:"AdapterRAM"`
	DriverVersion string  `json:"DriverVersion"`
	PNPDeviceID   string  `json:"PNPDeviceID"`
}

type regGPU struct {
	DriverDesc   string          `json:"DriverDesc"`
	QwMemorySize json.RawMessage `json:"HardwareInformation.qwMemorySize"`
}

const windowsProbeScript = `[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; ` +
	`$ErrorActionPreference='SilentlyContinue'; ` +
	`$cpu=(Get-CimInstance Win32_Processor | Select-Object -First 1).Name; ` +
	`$ram=(Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory; ` +
	`$gpus=@(Get-CimInstance Win32_VideoController | Select-Object Name,AdapterRAM,DriverVersion,PNPDeviceID); ` +
	`$reg=@(Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}\0*' | Where-Object { $_.DriverDesc } | Select-Object DriverDesc,'HardwareInformation.qwMemorySize'); ` +
	`@{cpuName=$cpu;ramBytes=$ram;gpus=$gpus;regGpuMemory=$reg} | ConvertTo-Json -Depth 4 -Compress`

func windowsPowerShellPath() string {
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	return filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
}

func (d *Detector) getWindowsHardware(ctx context.Context, forceRefresh bool) (hwSnapshot, error) {
	return d.hw.GetOrProbe(ctx, forceRefresh, d.probeWindowsHardware)
}

func (d *Detector) probeWindowsHardware(ctx context.Context) (hwSnapshot, bool, error) {
	if d.nativeHWProbe != nil {
		if snap, ok := d.nativeHWProbe(); ok {
			return snap, true, nil
		}
	}

	var temp protocol.EnvReport
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	out, err := d.runner.RunWithEnv(probeCtx, nil, windowsPowerShellPath(), "-NoProfile", "-NonInteractive", "-Command", windowsProbeScript)
	if err != nil {
		if ctx.Err() != nil {
			return hwSnapshot{}, false, ctx.Err()
		}
		return hwSnapshot{
			warnings: []string{"Windows 硬件 CIM 探测失败，已降级返回基础信息"},
			at:       time.Now(),
		}, false, nil
	}
	parseWindowsHardwareJSON(out, &temp)

	return hwSnapshot{
		cpuName:  temp.CPUName,
		ramGB:    temp.RAMGB,
		gpus:     temp.GPUs,
		warnings: temp.Warnings,
		at:       time.Now(),
	}, true, nil
}

func parseWindowsHardwareJSON(raw []byte, report *protocol.EnvReport) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return
	}
	var payload windowsHardwarePayload
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		report.Warnings = append(report.Warnings, "Windows 硬件探测结果 JSON 解析失败")
		return
	}
	report.CPUName = strings.TrimSpace(payload.CPUName)
	if payload.RAMBytes > 0 {
		report.RAMGB = roundOneDecimal(payload.RAMBytes / (1024 * 1024 * 1024))
	}

	regMemMap := make(map[string]float64)
	for _, rg := range decodeSliceOrSingle[regGPU](payload.RegGPUMemory) {
		key := strings.ToLower(strings.TrimSpace(rg.DriverDesc))
		if mem := parseRegistryMemoryBytes(rg.QwMemorySize); key != "" && mem > regMemMap[key] {
			regMemMap[key] = mem
		}
	}

	for _, g := range decodeSliceOrSingle[wmiGPU](payload.GPUs) {
		name := strings.TrimSpace(g.Name)
		if name == "" || isVirtualDisplayAdapter(name, g.PNPDeviceID) {
			continue
		}
		vramBytes := g.AdapterRAM
		if exact, ok := regMemMap[strings.ToLower(name)]; ok && exact > vramBytes {
			vramBytes = exact
		}
		vramGB := roundOneDecimal(vramBytes / (1024 * 1024 * 1024))
		vendor := classifyVendor(name, g.PNPDeviceID)
		report.GPUs = append(report.GPUs, protocol.GPUInfo{
			Name:          name,
			Vendor:        vendor,
			VRAMGB:        vramGB,
			DriverVersion: strings.TrimSpace(g.DriverVersion),
			IsDiscrete:    isLikelyDiscreteGPU(name, vendor, vramGB),
		})
	}
}

func parseRegistryMemoryBytes(raw json.RawMessage) float64 {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0
	}
	var num float64
	if err := json.Unmarshal([]byte(trimmed), &num); err == nil && num > 0 {
		return num
	}
	// Some Windows display drivers store qwMemorySize as REG_BINARY (8-byte little-endian uint64).
	var rawBytes []byte
	if err := json.Unmarshal([]byte(trimmed), &rawBytes); err == nil {
		if len(rawBytes) == 8 {
			return float64(binary.LittleEndian.Uint64(rawBytes))
		}
		if len(rawBytes) == 4 {
			return float64(binary.LittleEndian.Uint32(rawBytes))
		}
	}
	return 0
}

func decodeSliceOrSingle[T any](raw json.RawMessage) []T {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var slice []T
	if err := json.Unmarshal([]byte(trimmed), &slice); err == nil {
		return slice
	}
	var single T
	if err := json.Unmarshal([]byte(trimmed), &single); err == nil {
		return []T{single}
	}
	return nil
}

// isVirtualDisplayAdapter prioritizes hardware bus identity (PCI\VEN_) over name matching
// so software/remote virtual adapters are excluded without brittle vendor blacklists.
func isVirtualDisplayAdapter(name, pnpDeviceID string) bool {
	pnp := strings.ToUpper(strings.TrimSpace(pnpDeviceID))
	if pnp != "" {
		return !strings.HasPrefix(pnp, `PCI\VEN_`)
	}
	lower := strings.ToLower(name)
	for _, token := range []string{"virtual", "microsoft basic", "remote display", "indirect display"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func classifyVendor(name, pnpDeviceID string) string {
	pnp := strings.ToUpper(strings.TrimSpace(pnpDeviceID))
	switch {
	case strings.Contains(pnp, "VEN_1002"):
		return "amd"
	case strings.Contains(pnp, "VEN_10DE"):
		return "nvidia"
	case strings.Contains(pnp, "VEN_8086"):
		return "intel"
	}
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "amd") || strings.Contains(lower, "radeon"):
		return "amd"
	case strings.Contains(lower, "nvidia") || strings.Contains(lower, "geforce") || strings.Contains(lower, "rtx") || strings.Contains(lower, "gtx") || strings.Contains(lower, "quadro") || strings.Contains(lower, "tesla"):
		return "nvidia"
	case strings.Contains(lower, "intel"):
		return "intel"
	default:
		return "none"
	}
}

func isLikelyDiscreteGPU(name, vendor string, vramGB float64) bool {
	lower := strings.ToLower(name)
	switch vendor {
	case "nvidia":
		return true
	case "amd":
		// Exclude integrated Ryzen APU graphics (e.g. "Radeon(TM) Vega 8 Graphics", "Radeon 780M").
		for _, igpu := range []string{
			"radeon(tm) graphics", "radeon graphics",
			"vega 3", "vega 6", "vega 7", "vega 8", "vega 9", "vega 10", "vega 11",
			"610m", "660m", "680m", "740m", "760m", "780m", "880m", "890m",
		} {
			if strings.Contains(lower, igpu) {
				return false
			}
		}
		for _, dgpu := range []string{"rx ", "rx6", "rx7", "rx9", "pro ", "radeon vii", "radeon r9", "vega 56", "vega 64", "w7", "w6"} {
			if strings.Contains(lower, dgpu) {
				return true
			}
		}
		return vramGB >= 4.0
	case "intel":
		if strings.Contains(lower, "arc") {
			if strings.Contains(lower, "a3") || strings.Contains(lower, "a5") || strings.Contains(lower, "a7") || strings.Contains(lower, "b5") || strings.Contains(lower, "b7") {
				return true
			}
			return vramGB >= 4.0
		}
		return false
	default:
		return false
	}
}

func selectPrimaryGPUIndex(gpus []protocol.GPUInfo) int {
	if len(gpus) == 0 {
		return -1
	}
	bestIdx := 0
	for i := 1; i < len(gpus); i++ {
		if gpus[i].IsDiscrete && !gpus[bestIdx].IsDiscrete {
			bestIdx = i
			continue
		}
		if gpus[i].IsDiscrete == gpus[bestIdx].IsDiscrete && gpus[i].VRAMGB > gpus[bestIdx].VRAMGB {
			bestIdx = i
		}
	}
	return bestIdx
}

func selectPrimaryGPU(gpus []protocol.GPUInfo) *protocol.GPUInfo {
	idx := selectPrimaryGPUIndex(gpus)
	if idx < 0 {
		return nil
	}
	chosen := gpus[idx]
	return &chosen
}
