package manager

import (
	"context"
	"fmt"
	"os"
	"strings"

	"example.com/ghrd/internal/github"
	"example.com/ghrd/internal/state"
)

// Remove unregisters and removes selected managed runners. A count target
// removes the newest N registered runners; all removes every registration;
// named targets remove only those instances.
func (m *Manager) Remove(ctx context.Context, selection Selection) error {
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

	var targets []state.Runner
	switch selection.Kind {
	case SelectAll:
		targets = sortedByNewest(current.Runners)
	case SelectCount:
		if selection.Count > len(current.Runners) {
			return fmt.Errorf("cannot remove %d runners: only %d are managed", selection.Count, len(current.Runners))
		}
		targets = sortedByNewest(current.Runners)[:selection.Count]
	case SelectNames:
		targets, err = selectNamed(current, selection.Names)
		if err != nil {
			return err
		}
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
		fmt.Fprintf(m.out, "removing %s\n", runner.Name)
		if err := m.deleteRemoteRunner(ctx, api, runner); err != nil {
			errs = append(errs, fmt.Errorf("unregister runner %s: %w", runner.Name, err))
			continue
		}
		stopCtx, cancel := context.WithTimeout(ctx, mustDuration(m.cfg.StopTimeout))
		stopErr := m.service.Stop(stopCtx, runner.Name)
		cancel()
		if stopErr != nil {
			errs = append(errs, fmt.Errorf("runner %s was unregistered but its service could not be stopped: %w", runner.Name, stopErr))
			continue
		}
		if cleanupErr := m.removeLocalRunner(runner, current); cleanupErr != nil {
			errs = append(errs, cleanupErr)
			continue
		}
		fmt.Fprintf(m.out, "removed %s (remote runner id %d deleted)\n", runner.Name, runner.ID)
	}
	return errorList(errs)
}

func (m *Manager) ensureNotBusy(ctx context.Context, api *github.Client, targets []state.Runner) error {
	remote, err := api.ListRunners(ctx)
	if err != nil {
		return fmt.Errorf("check runner activity before changing it: %w", err)
	}
	var busy []string
	for _, target := range targets {
		if runner, found := findRemoteRunner(remote, target.Name); found && runner.Busy {
			busy = append(busy, target.Name)
		}
	}
	if len(busy) > 0 {
		return fmt.Errorf("refusing to change busy runner(s): %s; wait for jobs to finish and retry", strings.Join(busy, ", "))
	}
	return nil
}

func (m *Manager) deleteRemoteRunner(ctx context.Context, api *github.Client, runner state.Runner) error {
	if runner.ID > 0 {
		err := api.DeleteRunner(ctx, runner.ID)
		if err == nil {
			return nil
		}
		if !github.IsNotFound(err) {
			return err
		}
	}
	runners, err := api.ListRunners(ctx)
	if err != nil {
		return fmt.Errorf("look up runner by name: %w", err)
	}
	remote, found := findRemoteRunner(runners, runner.Name)
	if !found {
		return nil
	}
	if remote.ID == runner.ID {
		return nil
	}
	if err := api.DeleteRunner(ctx, remote.ID); err != nil && !github.IsNotFound(err) {
		return err
	}
	return nil
}

func (m *Manager) removeLocalRunner(runner state.Runner, current *state.State) error {
	if err := m.service.Remove(runner.Name); err != nil {
		return fmt.Errorf("remove service for %s: %w", runner.Name, err)
	}
	dir, err := m.runnerDir(runner.Name)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove directory for %s: %w", runner.Name, err)
	}
	current.RemoveName(runner.Name)
	if err := m.store.Save(current); err != nil {
		return fmt.Errorf("save state after removing %s: %w", runner.Name, err)
	}
	return nil
}
