//go:build windows

package lifecycle

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// BindChildProcessesToSelf puts the current process into a kill-on-close Job Object so every child
// it spawns (DSH, voice sidecar, llama-server) dies with it even if the server is force-killed.
// The job handle is deliberately never closed: the OS closes it when this process exits.
func BindChildProcessesToSelf() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	// Allow explicitly flagged breakaway children (the self-update helper) to outlive the server
	// during in-place binary replacement, while normal children stay bound to kill-on-close.
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return fmt.Errorf("configure kill-on-close job object: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		_ = windows.CloseHandle(job)
		return fmt.Errorf("assign server process to job object: %w", err)
	}
	return nil
}
