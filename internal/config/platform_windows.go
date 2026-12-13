//go:build windows

package config

import (
	"os"
	"path/filepath"
)

func defaultInstallDir() string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "ghrd")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "ghrd")
	}
	return filepath.Join(home, "ghrd")
}

// IsRoot reports whether the current process has root privileges.
func IsRoot() bool {
	return false
}
