package manager

import (
	"context"
	"fmt"

	"example.com/ghrd/internal/state"
)

// Stop stops selected active runner services without unregistering them. A
// count target stops the newest N active runners; all stops every active
// runner. Named targets affect only those instances.
func (m *Manager) Stop(ctx context.Context, selection Selection) error {
	if err := validateSelection(selection); err != nil {
		return err
	}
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
		if selection.Kind == SelectNames {
			_, err := selectNamed(current, selection.Names)
			return err
		}
		fmt.Fprintln(m.out, "no managed runners")
		return nil
	}

	var candidates []state.Runner
	switch selection.Kind {
	case SelectNames:
		candidates, err = selectNamed(current, selection.Names)
		if err != nil {
			return err
		}
	default:
		candidates = sortedByNewest(current.Runners)
	}

	var active []state.Runner
	for _, runner := range candidates {
		status, err := m.service.Active(ctx, runner.Name)
		if err != nil {
			return fmt.Errorf("check service for %s: %w", runner.Name, err)
		}
		if status == "active" {
			active = append(active, runner)
		} else if selection.Kind == SelectNames {
			fmt.Fprintf(m.out, "%s is already stopped\n", runner.Name)
		}
	}
	if selection.Kind == SelectCount {
		if selection.Count > len(active) {
			return fmt.Errorf("cannot stop %d runners: only %d are running", selection.Count, len(active))
		}
		active = active[:selection.Count]
	}
	if len(active) == 0 {
		if selection.Kind != SelectNames {
			fmt.Fprintln(m.out, "no running runners")
		}
		return nil
	}

	api, err := m.githubClient()
	if err != nil {
		return err
	}
	if err := m.ensureNotBusy(ctx, api, active); err != nil {
		return err
	}
	var errs []error
	for _, runner := range active {
		fmt.Fprintf(m.out, "stopping %s\n", runner.Name)
		stopCtx, cancel := context.WithTimeout(ctx, mustDuration(m.cfg.StopTimeout))
		stopErr := m.service.Stop(stopCtx, runner.Name)
		cancel()
		if stopErr != nil {
			errs = append(errs, fmt.Errorf("stop service for %s: %w", runner.Name, stopErr))
			continue
		}
		fmt.Fprintf(m.out, "stopped %s (registration kept)\n", runner.Name)
	}
	return errorList(errs)
}
