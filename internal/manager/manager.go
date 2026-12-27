// Package manager coordinates GitHub registration, local files, and services.
package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"example.com/ghrd/internal/config"
	"example.com/ghrd/internal/docker"
	"example.com/ghrd/internal/github"
	"example.com/ghrd/internal/gpu"
	"example.com/ghrd/internal/host"
	"example.com/ghrd/internal/install"
	"example.com/ghrd/internal/lock"
	"example.com/ghrd/internal/naming"
	"example.com/ghrd/internal/service"
	"example.com/ghrd/internal/state"
)

// Manager implements the ghrd operations.
type Manager struct {
	cfg     *config.Config
	out     io.Writer
	errOut  io.Writer
	version string
	service service.Manager
	store   *state.Store
}

// New creates a manager and prepares the installation directory.
func New(cfg *config.Config, out, errOut io.Writer, version string) (*Manager, error) {
	if cfg == nil {
		return nil, fmt.Errorf("configuration is nil")
	}
	if out == nil {
		out = io.Discard
	}
	if errOut == nil {
		errOut = io.Discard
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.Runner.InstallDir, 0o700); err != nil {
		return nil, fmt.Errorf("create install directory: %w", err)
	}
	serviceManager, err := service.New(cfg.ServiceScope())
	if err != nil {
		return nil, err
	}
	return &Manager{
		cfg:     cfg,
		out:     out,
		errOut:  errOut,
		version: version,
		service: serviceManager,
		store:   state.NewStore(cfg.Runner.InstallDir),
	}, nil
}

// StateStore exposes the state store for diagnostics and tests.
func (m *Manager) StateStore() *state.Store {
	return m.store
}

// Service exposes the configured service backend.
func (m *Manager) Service() service.Manager {
	return m.service
}

func (m *Manager) httpClient(timeout time.Duration) (*http.Client, error) {
	proxyURL, err := m.cfg.ProxyURL()
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: timeout}
	if proxyURL == nil {
		return client, nil
	}
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, fmt.Errorf("default HTTP transport is not *http.Transport")
	}
	cloned := transport.Clone()
	cloned.Proxy = http.ProxyURL(proxyURL)
	client.Transport = cloned
	return client, nil
}

func (m *Manager) githubClient() (*github.Client, error) {
	if err := m.cfg.ValidateGitHub(); err != nil {
		return nil, err
	}
	timeout, err := m.cfg.APIHTTPTimeout()
	if err != nil {
		return nil, err
	}
	client, err := m.httpClient(timeout)
	if err != nil {
		return nil, err
	}
	return github.New(github.Options{
		BaseURL:      m.cfg.GitHub.APIURL,
		Organization: m.cfg.GitHub.Organization,
		Token:        m.cfg.GitHub.Token,
		APIVersion:   m.cfg.GitHub.APIVersion,
		UserAgent:    "ghrd/" + m.version,
		HTTPClient:   client,
	})
}

func (m *Manager) acquireLock() (*lock.Lock, error) {
	if err := os.MkdirAll(m.cfg.Runner.InstallDir, 0o700); err != nil {
		return nil, fmt.Errorf("create install directory: %w", err)
	}
	return lock.Acquire(filepath.Join(m.cfg.Runner.InstallDir, ".ghrd.lock"))
}

func (m *Manager) loadState() (*state.State, error) {
	return m.store.Load()
}

func (m *Manager) runnerDir(name string) (string, error) {
	if !naming.IsValidName(name) {
		return "", fmt.Errorf("invalid runner name %q", name)
	}
	dir := filepath.Join(m.cfg.RunnerRoot(), name)
	relative, err := filepath.Rel(m.cfg.RunnerRoot(), dir)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("runner directory escapes installation root")
	}
	return dir, nil
}

func (m *Manager) spec(runner state.Runner) service.Spec {
	return service.Spec{
		Name:          runner.Name,
		Description:   "GitHub Actions runner " + runner.Name,
		WorkingDir:    filepath.Join(m.cfg.RunnerRoot(), runner.Name),
		ToolCache:     m.cfg.Runner.ToolCache,
		BuildxBuilder: m.cfg.Docker.SharedBuilder,
		Proxy:         m.cfg.Network.Proxy,
	}
}

var proxyEnvKeys = []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"}

func withProxyEnv(env []string, proxy string) []string {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" {
		return env
	}
	filtered := make([]string, 0, len(env)+len(proxyEnvKeys))
	for _, entry := range env {
		name := entry
		if index := strings.IndexByte(entry, '='); index >= 0 {
			name = entry[:index]
		}
		keep := true
		for _, key := range proxyEnvKeys {
			if strings.EqualFold(name, key) {
				keep = false
				break
			}
		}
		if keep {
			filtered = append(filtered, entry)
		}
	}
	for _, key := range proxyEnvKeys {
		filtered = append(filtered, key+"="+proxy)
	}
	return filtered
}

// ensureToolCache creates the shared runner tool cache directory when enabled.
// An empty runner.tool_cache keeps the previous per-runner _work/_tool behavior.
func (m *Manager) ensureToolCache() error {
	path := m.cfg.Runner.ToolCache
	if path == "" {
		return nil
	}
	if info, err := os.Stat(path); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("shared tool cache %s is not a directory", path)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect shared tool cache %s: %w", path, err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create shared tool cache %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("secure shared tool cache %s: %w", path, err)
	}
	return nil
}

// ensureSharedBuilder makes sure the configured Docker Buildx builder exists
// and is bootstrapped. An empty docker.shared_builder keeps ghrd Docker-neutral.
func (m *Manager) ensureSharedBuilder(ctx context.Context) error {
	name := m.cfg.Docker.SharedBuilder
	if name == "" {
		return nil
	}
	if err := docker.EnsureBuilder(ctx, name); err != nil {
		return fmt.Errorf("ensure shared Docker Buildx builder %s: %w", name, err)
	}
	return nil
}

func (m *Manager) installer() (*install.Installer, error) {
	timeout, err := m.cfg.DownloadTimeout()
	if err != nil {
		return nil, err
	}
	client, err := m.httpClient(timeout)
	if err != nil {
		return nil, err
	}
	return &install.Installer{
		Root:        m.cfg.Runner.InstallDir,
		Version:     m.cfg.Runner.Version,
		DownloadURL: m.cfg.Runner.DownloadURL,
		SHA256:      m.cfg.Runner.DownloadSHA256,
		HTTPClient:  client,
		Out:         m.out,
	}, nil
}

func (m *Manager) runnerLabels(ctx context.Context) ([]string, []string, error) {
	labels := mergeLabels(append([]string{"ghrd"}, m.cfg.Runner.ExtraLabels...)...)
	dockerInfo := docker.Detect(ctx)
	if dockerInfo.Installed && !dockerInfo.Available {
		fmt.Fprintf(m.errOut, "warning: Docker is installed but its daemon is unavailable: %s\n", dockerInfo.Err)
		fmt.Fprintln(m.errOut, "warning: docker label will not be added")
	}

	var gpuInfo gpu.Info
	if m.cfg.GPU.Enabled {
		gpuInfo = gpu.Detect(ctx)
		if !gpuInfo.Available {
			if m.cfg.GPU.Require {
				return nil, nil, fmt.Errorf("NVIDIA GPU is required but the check failed: %s", gpuInfo.Err)
			}
			fmt.Fprintf(m.errOut, "warning: NVIDIA GPU check failed: %s\n", gpuInfo.Err)
			fmt.Fprintln(m.errOut, "warning: starting runner without GPU labels")
		} else if m.cfg.GPU.AddLabels && gpuInfo.CUDAErr != "" {
			fmt.Fprintf(m.errOut, "warning: CUDA version check failed: %s\n", gpuInfo.CUDAErr)
			fmt.Fprintln(m.errOut, "warning: cuda12 label will not be added")
		}
	}
	labels = mergeLabels(append(labels, host.Labels(gpuInfo, dockerInfo, m.cfg.GPU.Enabled && m.cfg.GPU.AddLabels)...)...)
	gpuNames := make([]string, 0, len(gpuInfo.Devices))
	for _, device := range gpuInfo.Devices {
		gpuNames = append(gpuNames, device.Name)
	}
	return labels, gpuNames, nil
}

func mergeLabels(values ...string) []string {
	seen := make(map[string]bool)
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		key := strings.ToLower(value)
		if value == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, value)
	}
	return result
}

func sortedByNewest(runners []state.Runner) []state.Runner {
	result := append([]state.Runner(nil), runners...)
	sort.SliceStable(result, func(left, right int) bool {
		if result[left].CreatedAt.Equal(result[right].CreatedAt) {
			return result[left].Name > result[right].Name
		}
		return result[left].CreatedAt.After(result[right].CreatedAt)
	})
	return result
}

func remoteNameSet(runners []github.Runner) map[string]struct{} {
	result := make(map[string]struct{}, len(runners))
	for _, runner := range runners {
		result[strings.ToLower(runner.Name)] = struct{}{}
	}
	return result
}

func findRemoteRunner(runners []github.Runner, name string) (github.Runner, bool) {
	for _, runner := range runners {
		if strings.EqualFold(runner.Name, name) {
			return runner, true
		}
	}
	return github.Runner{}, false
}

func (m *Manager) startService(ctx context.Context, runner state.Runner) error {
	startCtx, cancel := context.WithTimeout(ctx, mustDuration(m.cfg.StartTimeout))
	defer cancel()
	if err := m.service.Start(startCtx, runner.Name); err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	status := "unknown"
	for {
		current, err := m.service.Active(startCtx, runner.Name)
		if err != nil {
			return err
		}
		status = current
		switch current {
		case "active":
			return nil
		case "failed", "inactive", "not-found", "deactivating":
			return fmt.Errorf("service for %s did not stay active (state: %s)", runner.Name, current)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service for %s did not become active in time (state: %s)", runner.Name, status)
		}
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-startCtx.Done():
			timer.Stop()
			return fmt.Errorf("waiting for service %s: %w", runner.Name, startCtx.Err())
		case <-timer.C:
		}
	}
}

func mustDuration(fn func() (time.Duration, error)) time.Duration {
	duration, err := fn()
	if err != nil {
		return 2 * time.Minute
	}
	return duration
}

func errorList(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	return errors.Join(errs...)
}
