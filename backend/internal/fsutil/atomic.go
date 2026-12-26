package fsutil

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// PreserveSentinelFile marks a staging or backup directory that holds unrecovered user data
	// so stale-staging pruning never deletes it even if a Windows NTFS file handle prevented renaming.
	PreserveSentinelFile = ".preserve-backup"

	// StaleStagingAge is the default retention window before abandoned staging folders are pruned.
	StaleStagingAge = time.Hour

	windowsRenameAttempts = 4
	windowsRenameDelay    = 15 * time.Millisecond
)

// RenameWithRetry retries os.Rename up to 4 times with short backoff to absorb transient
// Windows antivirus/indexer locks while returning immediately on permanent path errors.
func RenameWithRetry(src, dst string) error {
	var lastErr error
	for attempt := 0; attempt < windowsRenameAttempts; attempt++ {
		err := os.Rename(src, dst)
		if err == nil {
			return nil
		}
		lastErr = err
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrInvalid) {
			return err
		}
		if attempt+1 < windowsRenameAttempts {
			time.Sleep(windowsRenameDelay)
		}
	}
	return lastErr
}

// MarkDirPreserved writes a sibling sentinel file inside dir so PruneStaleStagingDirs skips it
// even when renaming dir itself is blocked by an open descendant file handle on Windows NTFS.
func MarkDirPreserved(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	return os.WriteFile(filepath.Join(dir, PreserveSentinelFile), []byte("preserved-backup\n"), 0o600)
}

// IsDirPreserved reports whether dir contains the preserve sentinel file.
// Any unexpected stat error fails closed (returns true) so ambiguous directories are never wiped.
func IsDirPreserved(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, PreserveSentinelFile))
	if err == nil {
		return true
	}
	return !errors.Is(err, os.ErrNotExist)
}

// PreserveBackupDir marks backupPath as preserved and attempts to move it out of a disposable
// staging folder into a sibling preserved-* (or hidden .preserved-*) directory under stageRoot.
// Returns movedOut=true when the caller may safely clean up the surrounding staging folder,
// or movedOut=false when the caller must keep the staging folder intact via PreserveStageDir.
func PreserveBackupDir(stageRoot, backupPath, label string, hidden bool) (preservedPath string, movedOut bool) {
	_ = MarkDirPreserved(backupPath)
	prefix := "preserved-"
	if hidden {
		prefix = ".preserved-"
	}
	preservedPath = filepath.Join(stageRoot, fmt.Sprintf("%s%s-%s", prefix, label, randomHex(4)))
	if err := RenameWithRetry(backupPath, preservedPath); err == nil {
		return preservedPath, true
	}
	return backupPath, false
}

// PreserveStageDir pins a staging directory against future stale cleanup by writing the sentinel
// file first, then best-effort renaming it to a preserved-* (or hidden .preserved-*) name.
func PreserveStageDir(stageDir string, hidden bool) string {
	_ = MarkDirPreserved(stageDir)
	base := filepath.Base(stageDir)
	var targetName string
	if hidden {
		targetName = ".preserved-" + strings.TrimPrefix(base, ".")
	} else {
		targetName = "preserved-" + base
	}
	targetPath := filepath.Join(filepath.Dir(stageDir), targetName)
	if err := RenameWithRetry(stageDir, targetPath); err == nil {
		return targetPath
	}
	return stageDir
}

// PruneStaleStagingDirs removes aged staging directories under stageRoot whose names match one
// of prefixes, while unconditionally skipping preserved-* / .preserved-* directories and any
// directory carrying PreserveSentinelFile (fail-closed on stat errors).
func PruneStaleStagingDirs(stageRoot string, maxAge time.Duration, prefixes []string) {
	entries, err := os.ReadDir(stageRoot)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "preserved-") || strings.HasPrefix(name, ".preserved-") {
			continue
		}
		if !matchesAnyPrefix(name, prefixes) {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.IsDir() || info.ModTime().After(cutoff) {
			continue
		}
		fullPath := filepath.Join(stageRoot, name)
		if IsDirPreserved(fullPath) {
			continue
		}
		_ = os.RemoveAll(fullPath)
	}
}

func matchesAnyPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
