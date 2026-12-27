//go:build linux

package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"example.com/ghrd/internal/config"
	"example.com/ghrd/internal/naming"
)

type systemdManager struct {
	scope     string
	systemctl string
	unitDir   string
}

// New returns a systemd-backed service manager.
func New(scope string) (Manager, error) {
	if err := ValidateScope(scope); err != nil {
		return nil, err
	}
	if scope == "system" && !config.IsRoot() {
		return nil, fmt.Errorf("system service scope requires root; run with sudo or set service.scope = \"user\"")
	}
	systemctl, err := exec.LookPath("systemctl")
	if err != nil {
		return nil, fmt.Errorf("systemctl was not found")
	}
	var unitDir string
	if scope == "system" {
		unitDir = "/etc/systemd/system"
	} else {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, fmt.Errorf("resolve user config directory: %w", err)
		}
		unitDir = filepath.Join(base, "systemd", "user")
	}
	return &systemdManager{scope: scope, systemctl: systemctl, unitDir: unitDir}, nil
}

func (m *systemdManager) Scope() string {
	return m.scope
}

func (m *systemdManager) Available() error {
	return nil
}

func (m *systemdManager) Ensure(spec Spec) error {
	if !naming.IsValidName(spec.Name) {
		return fmt.Errorf("invalid runner name %q", spec.Name)
	}
	if !filepath.IsAbs(spec.WorkingDir) {
		return fmt.Errorf("runner directory must be absolute")
	}
	unit := renderUnit(spec, m.scope)
	if err := os.MkdirAll(m.unitDir, 0o755); err != nil {
		return fmt.Errorf("create systemd unit directory: %w", err)
	}
	path := m.unitPath(spec.Name)
	tmp, err := os.CreateTemp(m.unitDir, ".ghrd-unit-*.tmp")
	if err != nil {
		return fmt.Errorf("create systemd unit: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.WriteString(unit); err != nil {
		cleanup()
		return fmt.Errorf("write systemd unit: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close systemd unit: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("install systemd unit: %w", err)
	}
	return m.daemonReload(context.Background())
}

func (m *systemdManager) Remove(name string) error {
	path := m.unitPath(name)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove systemd unit: %w", err)
	}
	if err := m.daemonReload(context.Background()); err != nil {
		return err
	}
	return nil
}

func (m *systemdManager) Start(ctx context.Context, name string) error {
	_, err := m.run(ctx, "start", m.unitName(name))
	return err
}

func (m *systemdManager) Stop(ctx context.Context, name string) error {
	if _, err := os.Stat(m.unitPath(name)); os.IsNotExist(err) {
		status, _ := m.Active(ctx, name)
		if status == "" || status == "inactive" || status == "failed" || status == "unknown" || status == "not-found" {
			return nil
		}
	}
	_, err := m.run(ctx, "stop", m.unitName(name))
	return err
}

func (m *systemdManager) Restart(ctx context.Context, name string) error {
	_, err := m.run(ctx, "restart", m.unitName(name))
	return err
}

func (m *systemdManager) Enable(ctx context.Context, name string) error {
	_, err := m.run(ctx, "enable", m.unitName(name))
	return err
}

func (m *systemdManager) Disable(ctx context.Context, name string) error {
	_, err := m.run(ctx, "disable", m.unitName(name))
	return err
}

func (m *systemdManager) Active(ctx context.Context, name string) (string, error) {
	if _, err := os.Stat(m.unitPath(name)); os.IsNotExist(err) {
		return "not-found", nil
	}
	return m.query(ctx, "is-active", m.unitName(name), "unknown")
}

func (m *systemdManager) Enabled(ctx context.Context, name string) (string, error) {
	if _, err := os.Stat(m.unitPath(name)); os.IsNotExist(err) {
		return "not-found", nil
	}
	return m.query(ctx, "is-enabled", m.unitName(name), "unknown")
}

// EnableLinger keeps user services running after logout and starts them at boot.
func (m *systemdManager) EnableLinger(ctx context.Context) error {
	if m.scope != "user" {
		return nil
	}
	current, err := user.Current()
	if err != nil {
		return fmt.Errorf("resolve current user: %w", err)
	}
	loginctl, err := exec.LookPath("loginctl")
	if err != nil {
		return fmt.Errorf("loginctl was not found")
	}
	cmd := exec.CommandContext(ctx, loginctl, "enable-linger", current.Username)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("enable systemd lingering: %s", commandError(err, output))
	}
	return nil
}

func (m *systemdManager) query(ctx context.Context, verb, unit, fallback string) (string, error) {
	args := m.baseArgs(verb, unit)
	cmd := exec.CommandContext(ctx, m.systemctl, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	status := strings.TrimSpace(string(output))
	if err == nil {
		if status == "" {
			return fallback, nil
		}
		return status, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		if exitErr.ExitCode() == 1 || exitErr.ExitCode() == 3 || exitErr.ExitCode() == 4 {
			if status == "" {
				return fallback, nil
			}
			return status, nil
		}
	}
	message := strings.TrimSpace(stderr.String())
	if message == "" {
		message = err.Error()
	}
	return fallback, fmt.Errorf("systemctl %s %s: %s", verb, unit, message)
}

func (m *systemdManager) run(ctx context.Context, verb, unit string) (string, error) {
	cmd := exec.CommandContext(ctx, m.systemctl, m.baseArgs(verb, unit)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("systemctl %s %s: %s", verb, unit, commandError(err, output))
	}
	return strings.TrimSpace(string(output)), nil
}

func (m *systemdManager) baseArgs(args ...string) []string {
	base := []string{"--no-pager"}
	if m.scope == "user" {
		base = append(base, "--user")
	}
	return append(base, args...)
}

func (m *systemdManager) daemonReload(ctx context.Context) error {
	args := []string{"--no-pager"}
	if m.scope == "user" {
		args = append(args, "--user")
	}
	args = append(args, "daemon-reload")
	cmd := exec.CommandContext(ctx, m.systemctl, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl daemon-reload: %s", commandError(err, output))
	}
	return nil
}

func (m *systemdManager) unitName(name string) string {
	return naming.UnitName(name)
}

func (m *systemdManager) unitPath(name string) string {
	return filepath.Join(m.unitDir, m.unitName(name))
}

func renderUnit(spec Spec, scope string) string {
	wantedBy := "multi-user.target"
	if scope == "user" {
		wantedBy = "default.target"
	}
	description := spec.Description
	if description == "" {
		description = "GitHub Actions runner " + spec.Name
	}
	runScript := filepath.Join(spec.WorkingDir, "run.sh")
	lines := []string{
		"[Unit]",
		"Description=" + systemdEscape(description),
		"After=network-online.target",
		"Wants=network-online.target",
		"",
		"[Service]",
		"Type=simple",
		"WorkingDirectory=" + systemdEscape(spec.WorkingDir),
		"ExecStart=/bin/bash " + systemdQuote(runScript),
		"Environment=RUNNER_ALLOW_RUNASROOT=1",
	}
	if spec.ToolCache != "" {
		lines = append(lines,
			"Environment="+systemdQuote("RUNNER_TOOL_CACHE="+spec.ToolCache),
			"Environment="+systemdQuote("AGENT_TOOLSDIRECTORY="+spec.ToolCache),
		)
	}
	if spec.BuildxBuilder != "" {
		lines = append(lines, "Environment="+systemdQuote("BUILDX_BUILDER="+spec.BuildxBuilder))
	}
	if proxy := strings.TrimSpace(spec.Proxy); proxy != "" {
		for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			lines = append(lines, "Environment="+systemdQuote(name+"="+proxy))
		}
	}
	lines = append(lines,
		"Restart=on-failure",
		"RestartSec=5",
		"TimeoutStopSec=60",
		"",
		"[Install]",
		"WantedBy="+wantedBy,
		"",
	)
	return strings.Join(lines, "\n")
}

func systemdQuote(value string) string {
	value = strings.ReplaceAll(value, "%", "%%")
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "\"", "\\\"")
	value = strings.ReplaceAll(value, "\n", "")
	value = strings.ReplaceAll(value, "\r", "")
	return "\"" + value + "\""
}

func systemdEscape(value string) string {
	value = strings.ReplaceAll(value, "%", "%%")
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.ReplaceAll(value, "\r", " ")
	return value
}

func commandError(err error, output []byte) string {
	message := strings.TrimSpace(string(output))
	if message == "" {
		message = err.Error()
	}
	if len(message) > 4096 {
		message = message[:4096]
	}
	return message
}
