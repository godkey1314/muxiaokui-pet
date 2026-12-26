//go:build !windows

package envcheck

func probeNativeHardware() (hwSnapshot, bool) {
	return hwSnapshot{}, false
}
