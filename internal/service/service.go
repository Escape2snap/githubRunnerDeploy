// Package service manages per-runner service units.
package service

import (
	"context"
	"fmt"
)

// Spec identifies one runner service.
type Spec struct {
	Name          string
	Description   string
	WorkingDir    string
	ToolCache     string
	BuildxBuilder string
	Proxy         string
}

// Manager is implemented by the platform service backend.
type Manager interface {
	Scope() string
	Available() error
	Ensure(spec Spec) error
	Remove(name string) error
	Start(ctx context.Context, name string) error
	Stop(ctx context.Context, name string) error
	Restart(ctx context.Context, name string) error
	Enable(ctx context.Context, name string) error
	Disable(ctx context.Context, name string) error
	Active(ctx context.Context, name string) (string, error)
	Enabled(ctx context.Context, name string) (string, error)
}

// LingerEnabler is implemented when user services need systemd lingering for
// boot-time startup.
type LingerEnabler interface {
	EnableLinger(ctx context.Context) error
}

// ValidateScope checks a resolved systemd scope name.
func ValidateScope(scope string) error {
	switch scope {
	case "system", "user":
		return nil
	case "auto":
		return fmt.Errorf("service scope must be resolved before use")
	default:
		return fmt.Errorf("unsupported service scope %q", scope)
	}
}
