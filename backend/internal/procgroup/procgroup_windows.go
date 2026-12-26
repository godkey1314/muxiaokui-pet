//go:build windows

package procgroup

import (
	"context"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	jobObjectBasicAccountingInformation int32 = 1
	defaultProcessGroupWaitTimeout            = 10 * time.Second
	processGroupPollInterval                  = 25 * time.Millisecond
	processExitStillActive             uint32 = 259
)

// jobObjectBasicAccountingInfo matches Win32 JOBOBJECT_BASIC_ACCOUNTING_INFORMATION (48 bytes).
type jobObjectBasicAccountingInfo struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

// ProcessGroup owns a per-subprocess Windows Job Object so stopping a managed child
// (such as a uv Python trampoline, llama-server, or isolated DSH node) atomically terminates
// the entire descendant process tree and waits until every child has fully exited.
//
// Ownership and PID-reuse safety:
//   - AttachProcessTree opens a kernel handle to rootPID and records its process creation time.
//   - TerminateAndWait / Close atomically take exclusive ownership of the Job and root handles
//     under g.mu before operating on them, preventing handle Use-After-Close races.
//   - When the Job Object is active (standard Windows 10/11), TerminateAndWait exclusively uses
//     TerminateJobObject + QueryInformationJobObject(ActiveProcesses == 0) and never kills by
//     raw PID, eliminating PID-reuse mis-kills after root exit.
type ProcessGroup struct {
	mu             sync.Mutex
	rootPID        int
	rootHandle     windows.Handle
	rootCreateTime windows.Filetime
	job            windows.Handle
	closed         bool
}

// AttachProcessTree creates a kill-on-close Job Object for rootPID and assigns rootPID
// plus any descendants already spawned in the brief Start->Attach window.
// Always returns a non-nil ProcessGroup; if nested Job assignment is denied by the host
// sandbox, TerminateAndWait safely falls back to creation-time-verified tree termination
// while rootHandle is still running.
func AttachProcessTree(rootPID int) *ProcessGroup {
	pg := &ProcessGroup{rootPID: rootPID}
	if rootPID <= 0 {
		return pg
	}
	rootH, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false,
		uint32(rootPID),
	)
	if err != nil {
		// Retry with narrower fallback rights if PROCESS_SET_QUOTA is denied.
		rootH, err = windows.OpenProcess(
			windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
			false,
			uint32(rootPID),
		)
		if err != nil {
			return pg
		}
	}
	pg.rootHandle = rootH
	if ct, ok := queryProcessCreationTime(rootH); ok {
		pg.rootCreateTime = ct
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return pg
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return pg
	}
	if err := windows.AssignProcessToJobObject(job, rootH); err != nil {
		_ = windows.CloseHandle(job)
		return pg
	}
	// Best-effort: assign any grandchildren spawned between cmd.Start() and AssignProcessToJobObject().
	for _, pid := range snapshotDescendantPIDs(uint32(rootPID)) {
		if pid == uint32(rootPID) {
			continue
		}
		if ch, openErr := windows.OpenProcess(
			windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
			false,
			pid,
		); openErr == nil {
			if ct, ok := queryProcessCreationTime(ch); !ok || filetimeGTE(ct, pg.rootCreateTime) {
				_ = windows.AssignProcessToJobObject(job, ch)
			}
			_ = windows.CloseHandle(ch)
		}
	}
	pg.job = job
	return pg
}

// HasJob reports whether this group is backed by a live Windows Job Object.
func (g *ProcessGroup) HasJob() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.closed && g.job != 0
}

// TerminateAndWait atomically terminates every process in the group and waits until all
// tracked processes (including grandchildren such as Python GPU workers) have fully exited.
// Idempotent and concurrency-safe: subsequent calls or concurrent Close() are no-ops.
func (g *ProcessGroup) TerminateAndWait(ctx context.Context, timeout time.Duration) {
	if g == nil {
		return
	}
	if timeout <= 0 {
		timeout = defaultProcessGroupWaitTimeout
	}

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	job := g.job
	g.job = 0
	rootH := g.rootHandle
	g.rootHandle = 0
	rootPID := g.rootPID
	g.rootPID = 0
	rootCT := g.rootCreateTime
	g.mu.Unlock()

	defer func() {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		if rootH != 0 {
			_ = windows.CloseHandle(rootH)
		}
	}()

	deadline := time.Now().Add(timeout)

	// Standard path: Job Object exclusively owns the process tree (100% immune to PID reuse).
	if job != 0 {
		_ = windows.TerminateJobObject(job, 1)
		for {
			jobEmpty := true
			if active, ok := queryJobActiveProcesses(job); ok && active > 0 {
				jobEmpty = false
			}
			rootDone := rootH == 0 || !isHandleStillRunning(rootH)
			if jobEmpty && rootDone {
				return
			}
			if time.Now().After(deadline) || (ctx != nil && ctx.Err() != nil) {
				return
			}
			time.Sleep(processGroupPollInterval)
		}
	}

	// Fallback path (sandbox denied nested Job): only enumerate tree while the original rootHandle
	// is still running so an exited rootPID can never be mis-killed after OS PID reuse.
	if rootH == 0 || !isHandleStillRunning(rootH) {
		return
	}
	handles := []windows.Handle{rootH}
	descHandles := openVerifiedDescendantHandles(rootPID, rootCT)
	defer func() {
		for _, h := range descHandles {
			_ = windows.CloseHandle(h)
		}
	}()
	handles = append(handles, descHandles...)
	for _, h := range handles {
		_ = windows.TerminateProcess(h, 1)
	}
	for {
		allExited := true
		for _, h := range handles {
			if isHandleStillRunning(h) {
				allExited = false
				break
			}
		}
		if allExited || time.Now().After(deadline) || (ctx != nil && ctx.Err() != nil) {
			return
		}
		time.Sleep(processGroupPollInterval)
	}
}

// Close releases underlying OS handles idempotently without blocking.
func (g *ProcessGroup) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	job := g.job
	g.job = 0
	rootH := g.rootHandle
	g.rootHandle = 0
	g.rootPID = 0
	g.mu.Unlock()

	if job != 0 {
		_ = windows.CloseHandle(job)
	}
	if rootH != 0 {
		_ = windows.CloseHandle(rootH)
	}
}

func queryJobActiveProcesses(job windows.Handle) (uint32, bool) {
	var acct jobObjectBasicAccountingInfo
	var retLen uint32
	err := windows.QueryInformationJobObject(
		job,
		jobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&acct)),
		uint32(unsafe.Sizeof(acct)),
		&retLen,
	)
	if err != nil {
		return 0, false
	}
	return acct.ActiveProcesses, true
}

func queryProcessCreationTime(h windows.Handle) (windows.Filetime, bool) {
	var create, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &create, &exit, &kernel, &user); err != nil {
		return windows.Filetime{}, false
	}
	return create, true
}

func filetimeGTE(a, b windows.Filetime) bool {
	if a.HighDateTime != b.HighDateTime {
		return a.HighDateTime > b.HighDateTime
	}
	return a.LowDateTime >= b.LowDateTime
}

func isHandleStillRunning(h windows.Handle) bool {
	if event, err := windows.WaitForSingleObject(h, 0); err == nil && event == windows.WAIT_OBJECT_0 {
		return false
	}
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == processExitStillActive
}

func openVerifiedDescendantHandles(rootPID int, rootCT windows.Filetime) []windows.Handle {
	if rootPID <= 0 {
		return nil
	}
	pids := snapshotDescendantPIDs(uint32(rootPID))
	handles := make([]windows.Handle, 0, len(pids))
	for _, pid := range pids {
		if pid == uint32(rootPID) {
			continue
		}
		h, err := windows.OpenProcess(
			windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
			false,
			pid,
		)
		if err != nil {
			continue
		}
		if ct, ok := queryProcessCreationTime(h); ok && !filetimeGTE(ct, rootCT) {
			_ = windows.CloseHandle(h)
			continue
		}
		handles = append(handles, h)
	}
	return handles
}

func snapshotDescendantPIDs(rootPID uint32) []uint32 {
	if rootPID == 0 {
		return nil
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return []uint32{rootPID}
	}
	defer windows.CloseHandle(snap)

	children := make(map[uint32][]uint32)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err == nil {
		for {
			children[entry.ParentProcessID] = append(children[entry.ParentProcessID], entry.ProcessID)
			if err := windows.Process32Next(snap, &entry); err != nil {
				break
			}
		}
	}

	seen := map[uint32]bool{rootPID: true}
	queue := []uint32{rootPID}
	out := make([]uint32, 0, 8)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		out = append(out, cur)
		for _, child := range children[cur] {
			if !seen[child] {
				seen[child] = true
				queue = append(queue, child)
			}
		}
	}
	return out
}
