//go:build linux

package config

import (
	"os"
	"path/filepath"
)

func defaultInstallDir() string {
	if os.Geteuid() == 0 {
		return "/var/lib/ghrd"
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "ghrd")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "ghrd")
	}
	return filepath.Join(home, ".local", "share", "ghrd")
}

// IsRoot reports whether the current process has root privileges.
func IsRoot() bool {
	return os.Geteuid() == 0
}
