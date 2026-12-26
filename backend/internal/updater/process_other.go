//go:build !windows

package updater

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func StartDetachedUpdater(exePath string, args []string, workDir string) error {
	cmd := exec.Command(exePath, args...)
	cmd.Dir = workDir
	cmd.Env = CleanChildRuntimeEnv(os.Environ())
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: %v", ErrApplyFailed, err)
	}
	return nil
}

func LaunchDetachedApp(exePath, workDir string) error {
	cmd := exec.Command(exePath)
	cmd.Dir = workDir
	cmd.Env = CleanChildRuntimeEnv(os.Environ())
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("relaunch %s: %w", filepath.Base(exePath), err)
	}
	return nil
}

func WaitProcessExit(_ context.Context, _ int, _ time.Duration) bool {
	return true
}

func CloseSiblingDesktopApps(_ context.Context, _ string, _ time.Duration) []string {
	return nil
}

func CleanupLingeringServer(_ context.Context, _, _ string) {}
