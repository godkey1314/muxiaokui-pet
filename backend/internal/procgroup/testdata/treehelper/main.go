// Command treehelper spawns a long-lived grandchild process WITHOUT binding itself
// to any Windows Job Object, mirroring real third-party wrappers like uv/python/node.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

func main() {
	child := exec.Command("ping", "-n", "300", "127.0.0.1")
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start grandchild:", err)
		os.Exit(1)
	}
	fmt.Printf("CHILD_PID=%d\n", child.Process.Pid)
	time.Sleep(time.Hour)
}
