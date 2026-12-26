//go:build !windows

package envcheck

import (
	"os"
	"runtime"
)

type platformMetricsState struct{}

func newPlatformMetricsState() *platformMetricsState {
	return &platformMetricsState{}
}

func (s *platformMetricsState) readGPUVRAMStats(targetLUID string) (uint64, bool, map[int]uint64) {
	return 0, false, nil
}

func (s *platformMetricsState) close() {}

func readLiveRAMStats() (usedGB float64, totalGB float64, percent float64, ok bool) {
	return 0, 0, 0, false
}

func readSystemCPUTimes() (idle, kernel, user uint64, ok bool) {
	return 0, 0, 0, false
}

type processTreeSnapshot struct{}

func captureProcessTreeSnapshot() *processTreeSnapshot {
	return &processTreeSnapshot{}
}

func (s *processTreeSnapshot) singleProcessMemoryMB(pid int) float64 {
	if pid != os.Getpid() {
		return 0
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.Sys) / (1024 * 1024)
}

func (s *processTreeSnapshot) treePIDs(rootPID int) []int {
	if rootPID <= 0 {
		return nil
	}
	return []int{rootPID}
}

func (s *processTreeSnapshot) processName(pid int) string {
	return ""
}

func (s *processTreeSnapshot) detectCompanionWindowLabel(pid int) (string, bool) {
	return "", false
}
