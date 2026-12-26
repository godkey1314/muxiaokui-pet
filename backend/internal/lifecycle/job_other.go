//go:build !windows

package lifecycle

// BindChildProcessesToSelf is a no-op outside Windows (the desktop shell is Windows-only).
func BindChildProcessesToSelf() error { return nil }
