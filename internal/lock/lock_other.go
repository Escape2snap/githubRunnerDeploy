//go:build !linux

package lock

import (
	"fmt"
	"os"
)

// Lock is a best-effort lock on platforms without flock support.
type Lock struct {
	file *os.File
}

// Acquire opens the lock file. Windows service deployment is not implemented yet.
func Acquire(path string) (*Lock, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	return &Lock{file: file}, nil
}

// Close releases the lock file.
func (l *Lock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}
