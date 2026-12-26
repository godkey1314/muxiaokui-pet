//go:build windows

package procgroup

import (
	"bufio"
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func pidAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == processExitStillActive
}

func forceKillPID(pid int) {
	if pid <= 0 {
		return
	}
	if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
		_ = windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
	}
}

func startTreeHelper(t *testing.T, bin string) (*exec.Cmd, int) {
	t.Helper()
	cmd := exec.Command(bin)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start treehelper: %v", err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("read grandchild pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(line), "CHILD_PID="))
	if err != nil || childPID <= 0 {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("parse grandchild pid from %q: %v", line, err)
	}
	return cmd, childPID
}

func TestProcessGroupTerminatesGrandchildWithoutSelfJob(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "treehelper.exe")
	if out, err := exec.Command("go", "build", "-o", bin, "./testdata/treehelper").CombinedOutput(); err != nil {
		t.Fatalf("build treehelper: %v\n%s", err, out)
	}

	// 1. Positive control: killing a plain wrapper (without self-Job) via Process.Kill() leaves its grandchild alive!
	ctrlCmd, ctrlGrandchildPID := startTreeHelper(t, bin)
	t.Cleanup(func() {
		_ = ctrlCmd.Process.Kill()
		_ = ctrlCmd.Wait()
		forceKillPID(ctrlGrandchildPID)
	})
	if err := ctrlCmd.Process.Kill(); err != nil {
		t.Fatalf("kill control helper: %v", err)
	}
	_ = ctrlCmd.Wait()
	time.Sleep(100 * time.Millisecond)
	if !pidAlive(ctrlGrandchildPID) {
		t.Fatalf("positive control invalid: plain Process.Kill() did not leave grandchild %d alive", ctrlGrandchildPID)
	}
	forceKillPID(ctrlGrandchildPID)

	// 2. Under test: AttachProcessTree + TerminateAndWait MUST kill BOTH plain wrapper and grandchild
	// before returning, and must remain idempotent/safe on repeat TerminateAndWait / Close.
	helperCmd, grandchildPID := startTreeHelper(t, bin)
	helperPID := helperCmd.Process.Pid
	pg := AttachProcessTree(helperPID)
	t.Cleanup(func() {
		pg.TerminateAndWait(context.Background(), 3*time.Second)
		_ = helperCmd.Wait()
		forceKillPID(grandchildPID)
	})
	if !pg.HasJob() {
		t.Fatalf("expected nested Windows Job Object to attach on host Windows")
	}
	if !pidAlive(helperPID) || !pidAlive(grandchildPID) {
		t.Fatalf("expected helper (%d) and grandchild (%d) alive before TerminateAndWait", helperPID, grandchildPID)
	}

	pg.TerminateAndWait(context.Background(), 5*time.Second)
	_ = helperCmd.Wait()

	if pidAlive(helperPID) {
		t.Fatalf("helper pid %d still alive immediately after TerminateAndWait returned", helperPID)
	}
	if pidAlive(grandchildPID) {
		t.Fatalf("grandchild pid %d survived ProcessGroup.TerminateAndWait (orphan leak)", grandchildPID)
	}

	// Idempotent re-entry and concurrent Close after termination must not panic or touch reused PIDs.
	pg.TerminateAndWait(context.Background(), time.Second)
	pg.Close()
}
