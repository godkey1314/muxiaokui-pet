// Command jobhelper binds itself to a kill-on-close job, spawns a long-lived child and reports its PID.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	"muxiaokui-companion/internal/lifecycle"
)

func main() {
	if err := lifecycle.BindChildProcessesToSelf(); err != nil {
		fmt.Fprintln(os.Stderr, "bind:", err)
		os.Exit(1)
	}
	child := exec.Command("ping", "-n", "300", "127.0.0.1")
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start child:", err)
		os.Exit(1)
	}
	fmt.Printf("CHILD_PID=%d\n", child.Process.Pid)
	time.Sleep(time.Hour)
}
