//go:build !windows

package sysproxy

// Read returns an empty proxy configuration on non-Windows platforms.
func Read() Config {
	return Config{}
}
