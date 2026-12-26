//go:build windows

package sysproxy

import "golang.org/x/sys/windows/registry"

const windowsInternetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// Read returns the current user's Windows WinINet manual proxy settings read-only.
// PAC/WPAD scripts (AutoConfigURL/AutoDetect) are intentionally not executed for safety.
func Read() Config {
	k, err := registry.OpenKey(registry.CURRENT_USER, windowsInternetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return Config{}
	}
	defer k.Close()

	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return Config{}
	}
	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil {
		return Config{}
	}
	override, _, _ := k.GetStringValue("ProxyOverride")
	return Config{
		Enabled:  true,
		Server:   server,
		Override: override,
	}
}
