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
	if want := filepath.Join(installDir, "tool-cache"); cfg.Runner.ToolCache != want {
		t.Fatalf("tool cache = %q, want %q", cfg.Runner.ToolCache, want)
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

func TestToolCacheConfig(t *testing.T) {
	installDir := t.TempDir()

	t.Run("relative path expands from config directory", func(t *testing.T) {
		path := writeConfig(t, minimalConfig(t, installDir)+"tool_cache = 'shared-tools'"+testNewline)
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(filepath.Dir(path), "shared-tools")
		if cfg.Runner.ToolCache != want {
			t.Fatalf("tool cache = %q, want %q", cfg.Runner.ToolCache, want)
		}
	})

	t.Run("empty value disables shared cache", func(t *testing.T) {
		cfg, err := Load(writeConfig(t, minimalConfig(t, installDir)+"tool_cache = ''"+testNewline))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Runner.ToolCache != "" {
			t.Fatalf("tool cache = %q, want disabled", cfg.Runner.ToolCache)
		}
	})

	t.Run("explicit absolute path is preserved", func(t *testing.T) {
		shared := filepath.Join(t.TempDir(), "tools")
		body := minimalConfig(t, installDir) + fmt.Sprintf("tool_cache = %q", shared) + testNewline
		cfg, err := Load(writeConfig(t, body))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Runner.ToolCache != shared {
			t.Fatalf("tool cache = %q, want %q", cfg.Runner.ToolCache, shared)
		}
	})
}

func TestDockerSharedBuilderConfig(t *testing.T) {
	installDir := t.TempDir()
	t.Run("default disabled", func(t *testing.T) {
		cfg, err := Load(writeConfig(t, minimalConfig(t, installDir)))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Docker.SharedBuilder != "" {
			t.Fatalf("shared builder = %q, want disabled", cfg.Docker.SharedBuilder)
		}
	})
	t.Run("name is trimmed", func(t *testing.T) {
		body := minimalConfig(t, installDir) + "[docker]" + testNewline + "shared_builder = '  ghrd-shared  '" + testNewline
		cfg, err := Load(writeConfig(t, body))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Docker.SharedBuilder != "ghrd-shared" {
			t.Fatalf("shared builder = %q, want ghrd-shared", cfg.Docker.SharedBuilder)
		}
	})
	for _, name := range []string{"bad name", "-leading", "builder/name", strings.Repeat("a", 64)} {
		t.Run("reject "+name, func(t *testing.T) {
			body := minimalConfig(t, installDir) + "[docker]" + testNewline + fmt.Sprintf("shared_builder = %q", name) + testNewline
			if _, err := Load(writeConfig(t, body)); err == nil || !strings.Contains(err.Error(), "docker.shared_builder") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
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

func TestProxyConfig(t *testing.T) {
	installDir := t.TempDir()
	cfg, err := Load(writeConfig(t, minimalConfig(t, installDir)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Network.Proxy != "" {
		t.Fatalf("default proxy = %q, want empty", cfg.Network.Proxy)
	}
	if parsed, err := cfg.ProxyURL(); err != nil || parsed != nil {
		t.Fatalf("default ProxyURL = %v, err = %v", parsed, err)
	}
	body := minimalConfig(t, installDir) + "[network]" + testNewline + "proxy = '  http://127.0.0.1:7890  '" + testNewline
	cfg, err = Load(writeConfig(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Network.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("proxy = %q", cfg.Network.Proxy)
	}
	parsed, err := cfg.ProxyURL()
	if err != nil || parsed == nil || parsed.Scheme != "http" || parsed.Host != "127.0.0.1:7890" {
		t.Fatalf("ProxyURL = %v, err = %v", parsed, err)
	}
	for _, value := range []string{"ftp://127.0.0.1:21", "http://", "not a url"} {
		t.Run("reject "+value, func(t *testing.T) {
			body := minimalConfig(t, installDir) + "[network]" + testNewline + fmt.Sprintf("proxy = %q", value) + testNewline
			if _, err := Load(writeConfig(t, body)); err == nil || !strings.Contains(err.Error(), "network.proxy") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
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
