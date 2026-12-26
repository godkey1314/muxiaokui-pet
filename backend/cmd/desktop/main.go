//go:build windows

package main

import "muxiaokui-companion/internal/desktopshell"

func main() {
	desktopshell.Run(desktopshell.ModePlayer)
}
