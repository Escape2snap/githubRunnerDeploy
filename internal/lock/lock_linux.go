//go:build linux

package lock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Lock is an advisory, process-scoped exclusive lock.
type Lock struct {
	file *os.File
}

// Acquire obtains a non-blocking exclusive lock.
func Acquire(path string) (*Lock, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("another ghrd operation is already running")
		}
		return nil, fmt.Errorf("lock state: %w", err)
	}
	return &Lock{file: file}, nil
}

// Close releases the lock.
func (l *Lock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	err := l.file.Close()
	l.file = nil
	return err
}
