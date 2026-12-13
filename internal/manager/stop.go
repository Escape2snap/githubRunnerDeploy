package manager

import (
	"context"
	"fmt"
	"os"
	"strings"

	"example.com/ghrd/internal/github"
	"example.com/ghrd/internal/state"
)

// Stop removes count managed runners, newest first. A count of zero removes all.
// Unregistering a runner deletes it from GitHub, which revokes its runner token.
func (m *Manager) Stop(ctx context.Context, count int) error {
	if count < 0 {
		return fmt.Errorf("runner count must not be negative")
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
		fmt.Fprintln(m.out, "no managed runners")
		return nil
	}
	if count == 0 || count > len(current.Runners) {
		if count > 0 {
			return fmt.Errorf("cannot stop %d runners: only %d are managed", count, len(current.Runners))
		}
		count = len(current.Runners)
	}
	api, err := m.githubClient()
	if err != nil {
		return err
	}
	targets := sortedByNewest(current.Runners)[:count]
	if err := m.ensureNotBusy(ctx, api, targets); err != nil {
		return err
	}
	var errs []error
	for _, runner := range targets {
		fmt.Fprintf(m.out, "stopping %s\n", runner.Name)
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
		cleanupErr := m.removeLocalRunner(runner, current)
		if cleanupErr != nil {
			errs = append(errs, cleanupErr)
			continue
		}
		fmt.Fprintf(m.out, "stopped %s (remote runner id %d deleted)\n", runner.Name, runner.ID)
	}
	return errorList(errs)
}

func (m *Manager) ensureNotBusy(ctx context.Context, api *github.Client, targets []state.Runner) error {
	remote, err := api.ListRunners(ctx)
	if err != nil {
		return fmt.Errorf("check runner activity before stopping: %w", err)
	}
	var busy []string
	for _, target := range targets {
		if runner, found := findRemoteRunner(remote, target.Name); found && runner.Busy {
			busy = append(busy, target.Name)
		}
	}
	if len(busy) > 0 {
		return fmt.Errorf("refusing to stop busy runner(s): %s; wait for jobs to finish and retry", strings.Join(busy, ", "))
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
