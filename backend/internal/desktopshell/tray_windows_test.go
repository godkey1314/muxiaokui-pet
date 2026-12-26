//go:build windows

package desktopshell

import "testing"

func TestTrayToggleMenuItem(t *testing.T) {
	cmd, label := trayToggleMenuItem(false)
	if cmd != petTrayCmdHide || label != "隐藏桌宠" {
		t.Fatalf("visible pet toggle item = (%d, %q), want (%d, %q)", cmd, label, petTrayCmdHide, "隐藏桌宠")
	}
	cmd, label = trayToggleMenuItem(true)
	if cmd != petTrayCmdShow || label != "显示桌宠" {
		t.Fatalf("hidden pet toggle item = (%d, %q), want (%d, %q)", cmd, label, petTrayCmdShow, "显示桌宠")
	}
}

func TestPetTrayTaskbarCreatedMatch(t *testing.T) {
	tray := &petTray{taskbarCreatedMsg: 0xC123}
	if !tray.isTaskbarCreated(0xC123) {
		t.Fatal("registered TaskbarCreated message must match")
	}
	if tray.isTaskbarCreated(0xC124) {
		t.Fatal("unrelated message must not match TaskbarCreated")
	}
	if (&petTray{}).isTaskbarCreated(0) {
		t.Fatal("unregistered tray must never match TaskbarCreated")
	}
	var nilTray *petTray
	if nilTray.isTaskbarCreated(0xC123) {
		t.Fatal("nil tray must never match TaskbarCreated")
	}
}
