package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testNewline = string(byte(10))

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "ghrd.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func minimalConfig(t *testing.T, installDir string) string {
	t.Helper()
	return strings.Join([]string{
		"[github]",
		"organization = 'example-org'",
		"token = 'test-token'",
		"",
		"[runner]",
		fmt.Sprintf("install_dir = %q", installDir),
		"",
	}, testNewline)
}

func TestLoadDefaults(t *testing.T) {
	installDir := t.TempDir()
	cfg, err := Load(writeConfig(t, minimalConfig(t, installDir)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GitHub.APIURL != DefaultAPIURL {
		t.Fatalf("APIURL = %q", cfg.GitHub.APIURL)
	}
	if cfg.GitHub.WebURL != DefaultWebURL {
		t.Fatalf("WebURL = %q", cfg.GitHub.WebURL)
	}
	if cfg.GitHub.APIVersion != DefaultAPIVersion {
		t.Fatalf("APIVersion = %q", cfg.GitHub.APIVersion)
	}
	if cfg.Runner.Version != DefaultRunnerVer {
		t.Fatalf("runner version = %q", cfg.Runner.Version)
	}
	if !strings.Contains(cfg.Runner.DownloadURL, DefaultRunnerVer) {
		t.Fatalf("download URL = %q", cfg.Runner.DownloadURL)
	}
	if !cfg.GPU.Enabled || !cfg.GPU.AddLabels {
		t.Fatalf("GPU defaults not applied: %+v", cfg.GPU)
	}
	if cfg.Service.Scope != "auto" {
		t.Fatalf("service scope = %q", cfg.Service.Scope)
	}
	if _, err := cfg.APIHTTPTimeout(); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.StartTimeout(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadOverridesAndExplicitFalse(t *testing.T) {
	installDir := t.TempDir()
	body := strings.Join([]string{
		"[github]",
		"organization = 'example-org'",
		"token = 'test-token'",
		"api_url = 'https://github.example/api/v3'",
		"web_url = 'https://github.example/'",
		"api_version = '2026-01-01'",
		"",
		"[runner]",
		"version = '2.338.2'",
		fmt.Sprintf("install_dir = %q", installDir),
		"work_folder = 'work'",
		"extra_labels = ['linux', 'fast']",
		"download_url = 'https://example.test/runner-{version}.tar.gz'",
		"",
		"[gpu]",
		"enabled = false",
		"add_labels = false",
		"require = false",
		"",
		"[service]",
		"scope = 'user'",
		"enable_on_start = true",
		"start_timeout = '3m'",
		"stop_timeout = '45s'",
		"",
		"[network]",
		"timeout = '20s'",
		"download_timeout = '2m'",
	}, testNewline)
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GPU.Enabled || cfg.GPU.AddLabels {
		t.Fatalf("explicit false was lost: %+v", cfg.GPU)
	}
	if cfg.GitHub.WebURL != "https://github.example" {
		t.Fatalf("web URL = %q", cfg.GitHub.WebURL)
	}
	if cfg.Runner.DownloadURL != "https://example.test/runner-2.338.2.tar.gz" {
		t.Fatalf("download URL = %q", cfg.Runner.DownloadURL)
	}
	if cfg.ServiceScope() != "user" {
		t.Fatalf("scope = %q", cfg.ServiceScope())
	}
	if !cfg.Service.EnableOnStart {
		t.Fatal("enable_on_start not set")
	}
	timeout, err := cfg.StartTimeout()
	if err != nil || timeout != 3*time.Minute {
		t.Fatalf("start timeout = %s, %v", timeout, err)
	}
}

func TestRelativeInstallDir(t *testing.T) {
	path := writeConfig(t, minimalConfig(t, "data"))
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(filepath.Dir(path), "data")
	if cfg.Runner.InstallDir != want {
		t.Fatalf("install dir = %q, want %q", cfg.Runner.InstallDir, want)
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	body := strings.Replace(
		minimalConfig(t, t.TempDir()),
		"token = 'test-token'",
		"token = 'test-token'"+testNewline+"nope = true",
		1,
	)
	_, err := Load(writeConfig(t, body))
	if err == nil || !strings.Contains(err.Error(), "unknown configuration keys") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidationErrors(t *testing.T) {
	installDir := t.TempDir()
	tests := []struct {
		name string
		body string
	}{
		{
			name: "bad organization",
			body: strings.Join([]string{
				"[github]",
				"organization = 'bad org'",
				"token = 'x'",
				"[runner]",
				fmt.Sprintf("install_dir = %q", installDir),
			}, testNewline),
		},
		{
			name: "gpu require disabled",
			body: strings.Join([]string{
				"[github]",
				"organization = 'example-org'",
				"[runner]",
				fmt.Sprintf("install_dir = %q", installDir),
				"[gpu]",
				"enabled = false",
				"require = true",
			}, testNewline),
		},
		{
			name: "bad label",
			body: strings.Join([]string{
				"[github]",
				"organization = 'example-org'",
				"[runner]",
				fmt.Sprintf("install_dir = %q", installDir),
				"extra_labels = ['bad label']",
			}, testNewline),
		},
		{
			name: "bad duration",
			body: strings.Join([]string{
				"[github]",
				"organization = 'example-org'",
				"[runner]",
				fmt.Sprintf("install_dir = %q", installDir),
				"[network]",
				"timeout = 'soon'",
			}, testNewline),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, test.body)); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestMissingConfig(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Fatal("expected missing config error")
	}
}

func TestValidateGitHubRequiresToken(t *testing.T) {
	cfg := Defaults()
	cfg.GitHub.Organization = "example-org"
	cfg.Runner.InstallDir = t.TempDir()
	cfg.Runner.DownloadURL = defaultDownloadURL(cfg.Runner.Version)
	if err := cfg.ValidateGitHub(); err == nil {
		t.Fatal("expected token error")
	}
}
