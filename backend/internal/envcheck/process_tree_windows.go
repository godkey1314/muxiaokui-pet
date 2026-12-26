//go:build windows

package envcheck

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	maxCompanionAncestorDepth = 16
	maxProcessTreeNodes       = 64
)

var procK32GetProcessMemoryInfo = kernel32DLL.NewProc("K32GetProcessMemoryInfo")

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

type processTreeSnapshot struct {
	children map[int][]int
	parent   map[int]int
	names    map[int]string
}

func captureProcessTreeSnapshot() *processTreeSnapshot {
	snap := &processTreeSnapshot{
		children: make(map[int][]int, 64),
		parent:   make(map[int]int, 128),
		names:    make(map[int]string, 128),
	}
	handle, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil || handle == windows.InvalidHandle {
		return snap
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(handle, &entry); err != nil {
		return snap
	}
	for {
		pid := int(entry.ProcessID)
		ppid := int(entry.ParentProcessID)
		if pid > 0 {
			if exeName := strings.TrimSpace(windows.UTF16ToString(entry.ExeFile[:])); exeName != "" {
				snap.names[pid] = exeName
			}
			if ppid > 0 && pid != ppid {
				snap.children[ppid] = append(snap.children[ppid], pid)
				snap.parent[pid] = ppid
			}
		}
		if err := windows.Process32Next(handle, &entry); err != nil {
			break
		}
	}
	return snap
}

func (s *processTreeSnapshot) singleProcessMemoryMB(pid int) float64 {
	if pid <= 0 {
		return 0
	}
	return readProcessWorkingSetMB(uint32(pid))
}

func collectProcessTreePIDs(children map[int][]int, rootPID int, limit int) []int {
	if rootPID <= 0 || limit <= 0 {
		return nil
	}
	visited := make(map[int]struct{}, 8)
	queue := make([]int, 0, 8)
	queue = append(queue, rootPID)
	visited[rootPID] = struct{}{}

	out := make([]int, 0, 8)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		out = append(out, cur)
		for _, child := range children[cur] {
			if len(visited) >= limit {
				break
			}
			if _, seen := visited[child]; !seen {
				visited[child] = struct{}{}
				queue = append(queue, child)
			}
		}
	}
	return out
}

func (s *processTreeSnapshot) treePIDs(rootPID int) []int {
	if s == nil {
		return nil
	}
	return collectProcessTreePIDs(s.children, rootPID, maxProcessTreeNodes)
}

func (s *processTreeSnapshot) processName(pid int) string {
	if s == nil || pid <= 0 {
		return ""
	}
	return s.names[pid]
}

func (s *processTreeSnapshot) detectCompanionWindowLabel(pid int) (string, bool) {
	if s == nil || pid <= 0 {
		return "", false
	}
	visited := make(map[int]struct{}, 4)
	cur := pid
	for depth := 0; depth < maxCompanionAncestorDepth && cur > 0; depth++ {
		if _, seen := visited[cur]; seen {
			break
		}
		visited[cur] = struct{}{}
		switch strings.ToLower(strings.TrimSpace(s.names[cur])) {
		case "muxiaokui-desktop.exe", "沐小葵桌宠.exe":
			return "桌宠窗口", true
		case "muxiaokui-studio.exe", "沐小葵桌宠后台.exe":
			return "管理端窗口", true
		}
		ppid, ok := s.parent[cur]
		if !ok || ppid <= 0 || ppid == cur {
			break
		}
		cur = ppid
	}
	return "", false
}

func readProcessWorkingSetMB(pid uint32) float64 {
	if pid == 0 {
		return 0
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil || h == 0 {
		return 0
	}
	defer func() { _ = windows.CloseHandle(h) }()

	var pmc processMemoryCounters
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	r1, _, _ := procK32GetProcessMemoryInfo.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(pmc.CB),
	)
	if r1 == 0 {
		return 0
	}
	return float64(pmc.WorkingSetSize) / (1024 * 1024)
}
