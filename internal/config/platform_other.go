//go:build !linux && !windows

package config

import (
	"os"
	"path/filepath"
)

func defaultInstallDir() string {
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
