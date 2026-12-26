package envcheck

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

const (
	bytesPerMB = 1024 * 1024

	vramProcessTopLimit       = 8
	companionProcessMinVRAMMB = 1.0
	externalProcessMinVRAMMB  = 8.0
	companionUIModuleID       = "ui"
)

type moduleAttribution struct {
	id    string
	label string
}

func buildVRAMProcessBreakdown(
	processLocalBytes map[int]uint64,
	pidModule map[int]moduleAttribution,
	nameLookup func(pid int) string,
	windowLookup func(pid int) (string, bool),
) (appTotalVRAMMB float64, topProcesses []protocol.GPUProcessMetricView) {
	if len(processLocalBytes) == 0 {
		return 0, nil
	}

	var companionTotalBytes uint64
	candidates := make([]protocol.GPUProcessMetricView, 0, len(processLocalBytes))

	for pid, rawBytes := range processLocalBytes {
		if pid <= 0 || rawBytes == 0 {
			continue
		}
		var modID, modLabel string
		var isCompanion bool
		if attr, ok := pidModule[pid]; ok {
			modID = attr.id
			modLabel = attr.label
			isCompanion = true
		} else if windowLookup != nil {
			if label, ok := windowLookup(pid); ok {
				modID = companionUIModuleID
				modLabel = label
				isCompanion = true
			}
		}

		if isCompanion {
			companionTotalBytes += rawBytes
		}

		vramMB := roundOneDecimal(bytesToMB(rawBytes))
		minMB := externalProcessMinVRAMMB
		if isCompanion {
			minMB = companionProcessMinVRAMMB
		}
		if vramMB < minMB {
			continue
		}

		rawName := ""
		if nameLookup != nil {
			rawName = nameLookup(pid)
		}
		candidates = append(candidates, protocol.GPUProcessMetricView{
			PID:         pid,
			Name:        sanitizeProcessName(rawName, pid),
			ModuleID:    modID,
			ModuleLabel: modLabel,
			IsCompanion: isCompanion,
			VRAMMB:      vramMB,
		})
	}

	appTotalVRAMMB = roundOneDecimal(bytesToMB(companionTotalBytes))
	if len(candidates) == 0 {
		return appTotalVRAMMB, nil
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].VRAMMB != candidates[j].VRAMMB {
			return candidates[i].VRAMMB > candidates[j].VRAMMB
		}
		return candidates[i].PID < candidates[j].PID
	})
	if len(candidates) > vramProcessTopLimit {
		candidates = candidates[:vramProcessTopLimit]
	}
	return appTotalVRAMMB, candidates
}

func bytesToMB(b uint64) float64 {
	return float64(b) / bytesPerMB
}

func sanitizeProcessName(raw string, pid int) string {
	name := strings.TrimSpace(raw)
	if idx := strings.LastIndexAny(name, `\/`); idx >= 0 {
		name = strings.TrimSpace(name[idx+1:])
	}
	if name == "" || name == "." || name == ".." {
		return fmt.Sprintf("pid-%d", pid)
	}
	return name
}

func normalizeModuleState(raw string, pid int) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ready", "running":
		return "running"
	case "starting", "warming", "loading":
		return "starting"
	case "stopping":
		return "stopping"
	case "error":
		return "error"
	default:
		if pid > 0 {
			return "running"
		}
		return "standby"
	}
}

func moduleStatePriority(state string) int {
	switch state {
	case "stopping":
		return 5
	case "starting":
		return 4
	case "running":
		return 3
	case "error":
		return 2
	default:
		return 1
	}
}

func mergeModuleMetricStates(a, b string) string {
	if moduleStatePriority(b) > moduleStatePriority(a) {
		return b
	}
	return a
}

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func roundTwoDecimals(v float64) float64 {
	return math.Round(v*100) / 100
}
