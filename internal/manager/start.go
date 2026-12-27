package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"example.com/ghrd/internal/github"
	"example.com/ghrd/internal/install"
	"example.com/ghrd/internal/naming"
	"example.com/ghrd/internal/state"
)

// Start ensures that at least the selected number of managed runners are active.
// A count target starts stopped registrations first and creates new runners only
// when needed. Named targets start only the named runners. Start never stops an
// already active runner.
func (m *Manager) Start(ctx context.Context, selection Selection) error {
	if err := validateSelection(selection); err != nil {
		return err
	}
	if selection.Kind == SelectAll {
		return fmt.Errorf("start requires a runner count or runner names")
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

	if selection.Kind == SelectNames {
		targets, err := selectNamed(current, selection.Names)
		if err != nil {
			return err
		}
		for _, runner := range targets {
			if err := m.ensureRunnerUnit(ctx, runner); err != nil {
				return err
			}
			status, err := m.service.Active(ctx, runner.Name)
			if err != nil {
				return fmt.Errorf("check service for %s: %w", runner.Name, err)
			}
			if status == "active" {
				fmt.Fprintf(m.out, "%s is already active\n", runner.Name)
				continue
			}
			if err := m.startService(ctx, runner); err != nil {
				return fmt.Errorf("start service for %s: %w", runner.Name, err)
			}
			fmt.Fprintf(m.out, "started existing runner %s\n", runner.Name)
		}
		return nil
	}

	active := 0
	var inactive []state.Runner
	for _, runner := range sortedByNewest(current.Runners) {
		if err := m.ensureRunnerUnit(ctx, runner); err != nil {
			return err
		}
		status, err := m.service.Active(ctx, runner.Name)
		if err != nil {
			return fmt.Errorf("check service for %s: %w", runner.Name, err)
		}
		if status == "active" {
			active++
			continue
		}
		inactive = append(inactive, runner)
	}
	if active >= selection.Count {
		fmt.Fprintf(m.out, "%d runner(s) active (target %d, registered %d)\n", active, selection.Count, len(current.Runners))
		return nil
	}

	need := selection.Count - active
	for _, runner := range inactive {
		if need == 0 {
			break
		}
		if err := m.startService(ctx, runner); err != nil {
			return fmt.Errorf("start service for %s: %w", runner.Name, err)
		}
		fmt.Fprintf(m.out, "started existing runner %s\n", runner.Name)
		need--
	}
	if need == 0 {
		fmt.Fprintf(m.out, "%d runner(s) active (target %d, registered %d)\n", selection.Count, selection.Count, len(current.Runners))
		return nil
	}

	api, err := m.githubClient()
	if err != nil {
		return err
	}
	remote, err := api.ListRunners(ctx)
	if err != nil {
		return fmt.Errorf("list organization runners: %w", err)
	}
	remoteNames := remoteNameSet(remote)
	machineHash, err := naming.MachineHash()
	if err != nil {
		return err
	}
	labels, gpuNames, err := m.runnerLabels(ctx)
	if err != nil {
		return err
	}
	installer, err := m.installer()
	if err != nil {
		return err
	}
	packageDir, err := installer.Ensure(ctx)
	if err != nil {
		return err
	}

	for index := 0; index < need; index++ {
		if err := m.startOne(ctx, api, current, remoteNames, machineHash, packageDir, labels, gpuNames); err != nil {
			return err
		}
	}
	fmt.Fprintf(m.out, "%d runner(s) active (target %d, registered %d)\n", selection.Count, selection.Count, len(current.Runners))
	return nil
}

func (m *Manager) ensureRunnerUnit(ctx context.Context, runner state.Runner) error {
	dir, err := m.runnerDir(runner.Name)
	if err != nil {
		return err
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("runner %s has no local directory %s; use rm to clean it up", runner.Name, dir)
	}
	if err := m.service.Ensure(m.spec(runner)); err != nil {
		return fmt.Errorf("install service for %s: %w", runner.Name, err)
	}
	if m.cfg.Service.EnableOnStart {
		if err := m.service.Enable(ctx, runner.Name); err != nil {
			return fmt.Errorf("enable service for %s: %w", runner.Name, err)
		}
	}
	return nil
}

func (m *Manager) startOne(
	ctx context.Context,
	api *github.Client,
	current *state.State,
	remoteNames map[string]struct{},
	machineHash, packageDir string,
	labels, gpuNames []string,
) (returnErr error) {
	name, err := m.uniqueName(current, remoteNames, machineHash)
	if err != nil {
		return err
	}
	dir, err := m.runnerDir(name)
	if err != nil {
		return err
	}
	fmt.Fprintf(m.out, "creating runner %s\n", name)
	if err := install.LinkTree(packageDir, dir); err != nil {
		return err
	}

	token, err := api.RegistrationToken(ctx)
	if err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("create registration token: %w", err)
	}
	configuredID, err := m.configure(ctx, dir, name, token.Token, labels)
	if err != nil {
		cleanupErr := m.cleanupFailedCreate(api, name, configuredID)
		return appendCleanupError(err, cleanupErr)
	}
	if configuredID <= 0 {
		configuredID, err = m.lookupRemoteID(ctx, api, name)
		if err != nil {
			cleanupErr := m.cleanupFailedCreate(api, name, 0)
			return appendCleanupError(fmt.Errorf("resolve registered runner id: %w", err), cleanupErr)
		}
	}

	runner := state.Runner{
		Name:      name,
		ID:        configuredID,
		CreatedAt: time.Now().UTC(),
		Version:   m.cfg.Runner.Version,
		Labels:    labels,
		GPUs:      gpuNames,
	}
	if err := m.service.Ensure(m.spec(runner)); err != nil {
		cleanupErr := m.cleanupFailedCreate(api, name, configuredID)
		return appendCleanupError(fmt.Errorf("install service: %w", err), cleanupErr)
	}
	if m.cfg.Service.EnableOnStart {
		if err := m.service.Enable(ctx, name); err != nil {
			cleanupErr := m.cleanupFailedCreate(api, name, configuredID)
			return appendCleanupError(fmt.Errorf("enable service: %w", err), cleanupErr)
		}
	}
	if err := m.startService(ctx, runner); err != nil {
		cleanupErr := m.cleanupFailedCreate(api, name, configuredID)
		return appendCleanupError(fmt.Errorf("start service: %w", err), cleanupErr)
	}

	current.Runners = append(current.Runners, runner)
	if err := m.store.Save(current); err != nil {
		cleanupErr := m.cleanupFailedCreate(api, name, configuredID)
		return appendCleanupError(fmt.Errorf("save local state: %w", err), cleanupErr)
	}
	remoteNames[strings.ToLower(name)] = struct{}{}
	fmt.Fprintf(m.out, "started %s (id=%d labels=%s)\n", name, configuredID, strings.Join(labels, ","))
	return nil
}

func (m *Manager) uniqueName(current *state.State, remoteNames map[string]struct{}, machineHash string) (string, error) {
	for attempt := 0; attempt < 50; attempt++ {
		name, err := naming.NewName(m.cfg.GitHub.Organization, machineHash, nil)
		if err != nil {
			return "", err
		}
		if current.Find(name) >= 0 {
			continue
		}
		if _, exists := remoteNames[strings.ToLower(name)]; exists {
			continue
		}
		dir, err := m.runnerDir(name)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			return name, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("could not allocate a unique runner name")
}

func (m *Manager) configure(ctx context.Context, dir, name, token string, labels []string) (int64, error) {
	configPath := filepath.Join(dir, "config.sh")
	if info, err := os.Stat(configPath); err != nil || info.IsDir() {
		return 0, fmt.Errorf("runner config.sh is missing")
	}
	args := []string{
		"--unattended",
		"--url", m.cfg.GitHub.WebURL + "/" + m.cfg.GitHub.Organization,
		"--token", token,
		"--name", name,
		"--work", m.cfg.Runner.WorkFolder,
		"--labels", strings.Join(labels, ","),
		"--disableupdate",
	}
	timeout, err := m.cfg.StartTimeout()
	if err != nil {
		return 0, err
	}
	configCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(configCtx, configPath, args...)
	cmd.Dir = dir
	cmd.Env = withProxyEnv(append(os.Environ(), "RUNNER_ALLOW_RUNASROOT=1"), m.cfg.Network.Proxy)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	runErr := cmd.Run()
	rendered := strings.ReplaceAll(output.String(), token, "[REDACTED]")
	logPath := filepath.Join(dir, ".ghrd-config.log")
	_ = os.WriteFile(logPath, []byte(rendered), 0o600)
	if runErr != nil {
		if configCtx.Err() != nil {
			return 0, fmt.Errorf("runner configuration timed out after %s", timeout)
		}
		return 0, fmt.Errorf("runner configuration failed: %s", tailText(rendered, 4000))
	}

	raw, err := os.ReadFile(filepath.Join(dir, ".runner"))
	if err != nil {
		return 0, nil
	}
	var value struct {
		AgentID int64 `json:"agentId"`
	}
	if err := json.Unmarshal(raw, &value); err != nil || value.AgentID <= 0 {
		return 0, nil
	}
	return value.AgentID, nil
}

func (m *Manager) lookupRemoteID(ctx context.Context, api *github.Client, name string) (int64, error) {
	runners, err := api.ListRunners(ctx)
	if err != nil {
		return 0, err
	}
	runner, found := findRemoteRunner(runners, name)
	if !found {
		return 0, fmt.Errorf("runner %s was not found in the organization", name)
	}
	return runner.ID, nil
}

func (m *Manager) cleanupFailedCreate(api *github.Client, name string, id int64) error {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var errs []error
	stopCtx, stopCancel := context.WithTimeout(cleanupCtx, 10*time.Second)
	if err := m.service.Stop(stopCtx, name); err != nil {
		errs = append(errs, fmt.Errorf("stop failed service: %w", err))
	}
	stopCancel()
	if err := m.service.Remove(name); err != nil {
		errs = append(errs, fmt.Errorf("remove service unit: %w", err))
	}
	remoteDeleted := true
	if id <= 0 {
		runners, err := api.ListRunners(cleanupCtx)
		if err != nil {
			remoteDeleted = false
			errs = append(errs, fmt.Errorf("look up runner for cleanup: %w", err))
		} else if remote, found := findRemoteRunner(runners, name); found {
			id = remote.ID
		} else {
			remoteDeleted = true
		}
	}
	if id > 0 {
		if err := api.DeleteRunner(cleanupCtx, id); err != nil && !github.IsNotFound(err) {
			remoteDeleted = false
			errs = append(errs, fmt.Errorf("delete remote runner %s (id=%d): %w", name, id, err))
		}
	}
	dir, err := m.runnerDir(name)
	if err != nil {
		errs = append(errs, err)
	} else if remoteDeleted {
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, fmt.Errorf("remove runner directory: %w", err))
		}
	}
	return errorList(errs)
}

func appendCleanupError(operation, cleanup error) error {
	if cleanup == nil {
		return operation
	}
	return fmt.Errorf("%w; cleanup was incomplete: %v", operation, cleanup)
}

func tailText(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) <= max {
		return value
	}
	return value[len(value)-max:]
}
