package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func findSiblingDesktopLauncher() string {
	exePath, err := os.Executable()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return ""
	}
	exeDir := filepath.Dir(exePath)
	parentDir := filepath.Dir(exeDir)
	candidates := []string{
		filepath.Join(exeDir, "沐小葵桌宠.exe"),
		filepath.Join(exeDir, "muxiaokui-desktop.exe"),
	}
	if strings.EqualFold(filepath.Base(exeDir), "app") {
		candidates = append(candidates,
			filepath.Join(parentDir, "沐小葵桌宠.exe"),
			filepath.Join(parentDir, "muxiaokui-desktop.exe"),
		)
	}
	for _, p := range candidates {
		if info, sErr := os.Stat(p); sErr == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func launchDesktopLauncher(exePath string) error {
	cmd := exec.Command(exePath)
	cmd.Dir = filepath.Dir(exePath)
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}
