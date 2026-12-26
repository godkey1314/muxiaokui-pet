package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenameWithRetryFastFailsPermanentNotExist(t *testing.T) {
	root := t.TempDir()
	start := time.Now()
	err := RenameWithRetry(filepath.Join(root, "missing-src"), filepath.Join(root, "dst"))
	elapsed := time.Since(start)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
	if elapsed >= windowsRenameDelay*2 {
		t.Fatalf("expected permanent ErrNotExist to return immediately without backoff, took %v", elapsed)
	}
}

func TestPruneStaleStagingDirsSkipsPreservedPrefixAndSentinel(t *testing.T) {
	stageRoot := t.TempDir()
	oldTime := time.Now().Add(-2 * time.Hour)

	stalePlain := filepath.Join(stageRoot, "import-old")
	staleSentinel := filepath.Join(stageRoot, "delete-stuck")
	stalePreserved := filepath.Join(stageRoot, "preserved-backup-1")
	staleHiddenPreserved := filepath.Join(stageRoot, ".preserved-backup-2")
	freshPlain := filepath.Join(stageRoot, "import-fresh")

	for _, dir := range []string{stalePlain, staleSentinel, stalePreserved, staleHiddenPreserved, freshPlain} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte("payload"), 0o644); err != nil {
			t.Fatalf("write payload in %s: %v", dir, err)
		}
	}

	// Mark delete-stuck with sentinel WITHOUT renaming its prefix (simulates NTFS parent rename blocked by handle).
	if err := MarkDirPreserved(staleSentinel); err != nil {
		t.Fatalf("MarkDirPreserved: %v", err)
	}
	for _, dir := range []string{stalePlain, staleSentinel, stalePreserved, staleHiddenPreserved} {
		if err := os.Chtimes(dir, oldTime, oldTime); err != nil {
			t.Fatalf("chtimes %s: %v", dir, err)
		}
	}

	PruneStaleStagingDirs(stageRoot, StaleStagingAge, []string{"import-", "delete-"})

	if _, err := os.Stat(stalePlain); !os.IsNotExist(err) {
		t.Fatalf("expected unmarked aged import-old pruned, stat err=%v", err)
	}
	for _, kept := range []string{staleSentinel, stalePreserved, staleHiddenPreserved, freshPlain} {
		if _, err := os.Stat(filepath.Join(kept, "data.txt")); err != nil {
			t.Fatalf("expected %s to survive pruning, err=%v", filepath.Base(kept), err)
		}
	}
}

func TestPreserveBackupDirAndPreserveStageDirWriteSentinel(t *testing.T) {
	stageRoot := t.TempDir()
	stageDir := filepath.Join(stageRoot, "bundle-import-abc")
	backupDir := filepath.Join(stageDir, "backup-local-a")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "keep.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	preservedPath, movedOut := PreserveBackupDir(stageRoot, backupDir, "backup-local-a", false)
	if !movedOut || !strings.HasPrefix(filepath.Base(preservedPath), "preserved-backup-local-a-") {
		t.Fatalf("unexpected PreserveBackupDir result: movedOut=%v path=%q", movedOut, preservedPath)
	}
	if !IsDirPreserved(preservedPath) {
		t.Fatalf("expected sentinel written inside %s", preservedPath)
	}

	stage2 := filepath.Join(stageRoot, ".staging-delete-xyz")
	if err := os.MkdirAll(stage2, 0o755); err != nil {
		t.Fatal(err)
	}
	finalStage := PreserveStageDir(stage2, true)
	if !strings.HasPrefix(filepath.Base(finalStage), ".preserved-") || !IsDirPreserved(finalStage) {
		t.Fatalf("expected hidden preserved stage with sentinel, got %q", finalStage)
	}
}
