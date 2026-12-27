package manager

import (
	"context"
	"fmt"
	"os"

	"example.com/ghrd/internal/state"
)

// Restart restarts all managed runner services or the named ones. Stopped
// runners are started as part of the restart. Registrations and local state
// are unchanged.
func (m *Manager) Restart(ctx context.Context, selection Selection) error {
	if err := validateSelection(selection); err != nil {
		return err
	}
	if selection.Kind == SelectCount {
		return fmt.Errorf("restart accepts runner names or all, not a runner count")
	}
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

	var targets []state.Runner
	switch selection.Kind {
	case SelectAll:
		if len(current.Runners) == 0 {
			fmt.Fprintln(m.out, "no managed runners")
			return nil
		}
		targets = sortedByNewest(current.Runners)
	case SelectNames:
		targets, err = selectNamed(current, selection.Names)
		if err != nil {
			return err
		}
	}
	for _, runner := range targets {
		dir, err := m.runnerDir(runner.Name)
		if err != nil {
			return err
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("runner %s has no local directory %s; use rm to clean it up", runner.Name, dir)
		}
	}
	if len(targets) == 0 {
		fmt.Fprintln(m.out, "no managed runners")
		return nil
	}
	api, err := m.githubClient()
	if err != nil {
		return err
	}
	if err := m.ensureNotBusy(ctx, api, targets); err != nil {
		return err
	}

	var errs []error
	for _, runner := range targets {
		if err := m.service.Ensure(m.spec(runner)); err != nil {
			errs = append(errs, fmt.Errorf("install service for %s: %w", runner.Name, err))
			continue
		}
		fmt.Fprintf(m.out, "restarting %s\n", runner.Name)
		restartCtx, cancel := context.WithTimeout(ctx, mustDuration(m.cfg.StartTimeout))
		restartErr := m.service.Restart(restartCtx, runner.Name)
		cancel()
		if restartErr != nil {
			errs = append(errs, fmt.Errorf("restart service for %s: %w", runner.Name, restartErr))
			continue
		}
		fmt.Fprintf(m.out, "restarted %s\n", runner.Name)
	}
	return errorList(errs)
}
