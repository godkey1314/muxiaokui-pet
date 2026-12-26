//go:build windows

package envcheck

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func DiskFreeGB(dir string) *float64 {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	probe := nearestExistingDir(abs)
	ptr, err := windows.UTF16PtrFromString(probe)
	if err != nil {
		return nil
	}
	var freeBytesAvailable, totalBytes, totalFreeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytesAvailable, &totalBytes, &totalFreeBytes); err != nil {
		return nil
	}
	gb := roundOneDecimal(float64(freeBytesAvailable) / (1024 * 1024 * 1024))
	return &gb
}

func nearestExistingDir(absPath string) string {
	cur := filepath.Clean(absPath)
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			if vol := filepath.VolumeName(absPath); vol != "" {
				return vol + `\`
			}
			return cur
		}
		cur = parent
	}
}
