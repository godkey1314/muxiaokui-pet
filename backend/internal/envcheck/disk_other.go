//go:build !windows

package envcheck

func DiskFreeGB(_ string) *float64 {
	return nil
}
