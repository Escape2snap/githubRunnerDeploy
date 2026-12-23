package manager

import (
	"context"
	"fmt"
	"os"
	"time"

	"example.com/ghrd/internal/service"
)

// Enable configures boot-time startup for every managed runner.
func (m *Manager) Enable(ctx context.Context, now bool) error {
	if err := m.service.Available(); err != nil {
		return err
	}
	lock, err := m.acquireLock()
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := m.ensureToolCache(); err != nil {
		return err
	}
	if err := m.ensureSharedBuilder(ctx); err != nil {
		return err
	}
	current, err := m.loadState()
	if err != nil {
		return err
	}
	if len(current.Runners) == 0 {
		fmt.Fprintln(m.out, "no managed runners")
		return nil
	}
	var errs []error
	for _, runner := range sortedByNewest(current.Runners) {
		dir, err := m.runnerDir(runner.Name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			errs = append(errs, fmt.Errorf("runner %s has no local directory %s", runner.Name, dir))
			continue
		}
		if err := m.service.Ensure(m.spec(runner)); err != nil {
			errs = append(errs, fmt.Errorf("install service for %s: %w", runner.Name, err))
			continue
		}
		if err := m.service.Enable(ctx, runner.Name); err != nil {
			errs = append(errs, fmt.Errorf("enable service for %s: %w", runner.Name, err))
			continue
		}
		if now {
			if err := m.startService(ctx, runner); err != nil {
				errs = append(errs, fmt.Errorf("start service for %s: %w", runner.Name, err))
				continue
			}
		}
		fmt.Fprintf(m.out, "enabled %s for boot\n", runner.Name)
	}
	if err := m.ensureLinger(ctx); err != nil {
		fmt.Fprintf(m.errOut, "warning: %s\n", err)
	}
	return errorList(errs)
}

// Disable turns off boot-time startup for every managed runner. With now it
// also stops the services, but it does not unregister them from GitHub.
func (m *Manager) Disable(ctx context.Context, now bool) error {
	if err := m.service.Available(); err != nil {
		return err
	}
	lock, err := m.acquireLock()
	if err != nil {
		return err
	}
	defer lock.Close()
	current, err := m.loadState()
	if err != nil {
		return err
	}
	if len(current.Runners) == 0 {
		fmt.Fprintln(m.out, "no managed runners")
		return nil
	}
	if now {
		api, err := m.githubClient()
		if err != nil {
			return err
		}
		if err := m.ensureNotBusy(ctx, api, current.Runners); err != nil {
			return err
		}
	}
	var errs []error
	for _, runner := range sortedByNewest(current.Runners) {
		if err := m.service.Disable(ctx, runner.Name); err != nil {
			errs = append(errs, fmt.Errorf("disable service for %s: %w", runner.Name, err))
			continue
		}
		if now {
			stopCtx, cancel := context.WithTimeout(ctx, mustDuration(m.cfg.StopTimeout))
			err := m.service.Stop(stopCtx, runner.Name)
			cancel()
			if err != nil {
				errs = append(errs, fmt.Errorf("stop service for %s: %w", runner.Name, err))
				continue
			}
		}
		if now {
			fmt.Fprintf(m.out, "disabled %s and stopped its service\n", runner.Name)
		} else {
			fmt.Fprintf(m.out, "disabled %s for boot\n", runner.Name)
		}
	}
	if now {
		fmt.Fprintln(m.out, "note: runners remain registered; use ghrd stop to remove them from GitHub")
	}
	return errorList(errs)
}

func (m *Manager) ensureLinger(ctx context.Context) error {
	enabler, ok := m.service.(service.LingerEnabler)
	if !ok || m.cfg.ServiceScope() != "user" {
		return nil
	}
	lingerCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := enabler.EnableLinger(lingerCtx); err != nil {
		return fmt.Errorf("systemd user services may not start at boot: %w", err)
	}
	return nil
}
