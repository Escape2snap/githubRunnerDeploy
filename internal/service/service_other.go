//go:build !linux

package service

import (
	"context"
	"fmt"
)

type unsupportedManager struct {
	scope string
}

// New returns a manager that reports an explicit unsupported error for service
// actions. Windows runner service deployment is planned but not yet implemented.
func New(scope string) (Manager, error) {
	if err := ValidateScope(scope); err != nil {
		return nil, err
	}
	return &unsupportedManager{scope: scope}, nil
}

func (m *unsupportedManager) Scope() string { return m.scope }

func (m *unsupportedManager) Available() error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Ensure(Spec) error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Remove(string) error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Start(context.Context, string) error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Stop(context.Context, string) error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Restart(context.Context, string) error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Enable(context.Context, string) error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Disable(context.Context, string) error {
	return fmt.Errorf("runner service management is not implemented on this platform")
}

func (m *unsupportedManager) Active(context.Context, string) (string, error) {
	return "unsupported", nil
}

func (m *unsupportedManager) Enabled(context.Context, string) (string, error) {
	return "unsupported", nil
}
