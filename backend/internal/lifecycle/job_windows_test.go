//go:build windows

package lifecycle

import (
	"bufio"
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
	return windows.GetExitCodeProcess(h, &code) == nil && code == 259 // STILL_ACTIVE
}

func TestBindChildProcessesToSelfKillsChildrenWhenServerIsForceKilled(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "jobhelper.exe")
	if out, err := exec.Command("go", "build", "-o", bin, "./testdata/jobhelper").CombinedOutput(); err != nil {
		t.Fatalf("build job helper: %v\n%s", err, out)
	}

	helper := exec.Command(bin)
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	t.Cleanup(func() { _ = helper.Process.Kill() })

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(line), "CHILD_PID="))
	if err != nil {
		t.Fatalf("parse child pid from %q: %v", line, err)
	}
	if !pidAlive(childPID) {
		t.Fatal("child must be running before the helper is killed")
	}

	if err := helper.Process.Kill(); err != nil {
		t.Fatalf("force-kill helper: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !pidAlive(childPID) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("child %d survived its force-killed parent (orphan)", childPID)
}
