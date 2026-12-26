//go:build windows

package modelmgr

import (
	"os"

	"golang.org/x/sys/windows"
)

// markFileSparse enables NTFS sparse allocation on the parallel .part handle via SyscallConn
// (avoiding os.File.Fd IOCP disassociation) so high-offset WriteAt calls do not stall zero-filling gaps.
func markFileSparse(f *os.File) {
	if f == nil {
		return
	}
	sc, err := f.SyscallConn()
	if err != nil {
		return
	}
	_ = sc.Control(func(fd uintptr) {
		var bytesReturned uint32
		_ = windows.DeviceIoControl(windows.Handle(fd), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &bytesReturned, nil)
	})
}
