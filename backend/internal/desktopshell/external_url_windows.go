//go:build windows

package desktopshell

import (
	"context"
	"log/slog"
	"net/url"
	"strings"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	maxExternalURLRunes = 2048
	shellExecuteOKMin   = 32
	swShowNormal        = 1
)

var (
	shell32DLL        = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = shell32DLL.NewProc("ShellExecuteW")
)

// isAllowedExternalURL 仅放行项目开源仓库、官方下载域名与创作者主页（douyin.com / iesdouyin.com / github.com / mengdaidai.cn）的 https 外链。
func isAllowedExternalURL(raw string) bool {
	if raw == "" || utf8.RuneCountInString(raw) > maxExternalURLRunes || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, base := range []string{"douyin.com", "iesdouyin.com", "github.com", "mengdaidai.cn"} {
		if host == base || strings.HasSuffix(host, "."+base) {
			return true
		}
	}
	return false
}

// openExternalURL 用系统默认浏览器打开已校验的 https 外链；ShellExecuteW 不经 cmd/shell，无命令注入面。
func openExternalURL(ctx context.Context, rawURL string, logger *slog.Logger) {
	if ctx != nil && ctx.Err() != nil {
		return
	}
	if !isAllowedExternalURL(rawURL) {
		return
	}
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	urlPtr, err := windows.UTF16PtrFromString(rawURL)
	if err != nil {
		return
	}
	ret, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verbPtr)), uintptr(unsafe.Pointer(urlPtr)), 0, 0, swShowNormal)
	if ret <= shellExecuteOKMin {
		if logger != nil {
			logger.Warn("failed to open external url in default browser", "shellExecuteResult", ret)
		}
		return
	}
	if logger != nil {
		u, parseErr := url.Parse(rawURL)
		host := ""
		if parseErr == nil {
			host = u.Hostname()
		}
		logger.Info("opened external url in default browser", "host", host)
	}
}
