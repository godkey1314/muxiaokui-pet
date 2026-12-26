package main

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func resolveProjectBaseDir() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	base := filepath.Base(wd)
	if base == "backend" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(wd), "doc")); err == nil {
			return filepath.Dir(wd)
		}
	}
	if strings.EqualFold(base, "app") {
		parent := filepath.Dir(wd)
		for _, marker := range []string{"沐小葵桌宠.exe", "muxiaokui-desktop.exe", "defaults"} {
			if _, err := os.Stat(filepath.Join(parent, marker)); err == nil {
				return parent
			}
		}
	}
	return wd
}

func resolveDir(baseDir, raw string) string {
	cleaned := filepath.Clean(raw)
	if filepath.IsAbs(cleaned) {
		return cleaned
	}
	return filepath.Join(baseDir, cleaned)
}

func resolvePlayerDistDir(baseDir, explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return resolveDir(baseDir, trimmed)
	}
	candidates := []string{
		filepath.Join(baseDir, "app", "player-dist"),
		filepath.Join(baseDir, "player-dist"),
		filepath.Join(baseDir, "web", "player"),
		filepath.Join(baseDir, "frontend", "apps", "player", "dist"),
	}
	for _, dir := range candidates {
		if info, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && !info.IsDir() {
			return dir
		}
	}
	return ""
}

func resolveStudioDistDir(baseDir, explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return resolveDir(baseDir, trimmed)
	}
	candidates := []string{
		filepath.Join(baseDir, "app", "studio-dist"),
		filepath.Join(baseDir, "studio-dist"),
		filepath.Join(baseDir, "web", "studio"),
		filepath.Join(baseDir, "frontend", "apps", "studio", "dist"),
	}
	for _, dir := range candidates {
		if info, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && !info.IsDir() {
			return dir
		}
	}
	return ""
}

func envOrDefault(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func loadDotEnvIfPresent(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		_ = os.Setenv(key, val)
	}
	return scanner.Err()
}
