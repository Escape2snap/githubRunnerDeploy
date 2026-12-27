package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	DefaultPath            = "ghrd.toml"
	DefaultAPIVersion      = "2026-03-10"
	DefaultRunnerVer       = "2.338.2"
	DefaultWebURL          = "https://github.com"
	DefaultAPIURL          = "https://api.github.com"
	DefaultAPITimeout      = 60 * time.Second
	DefaultStartTimeout    = 2 * time.Minute
	DefaultStopTimeout     = 30 * time.Second
	DefaultDownloadTimeout = 15 * time.Minute
)

var (
	orgPattern     = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	labelPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	builderPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	versionPattern = regexp.MustCompile(`^[0-9]+.[0-9]+.[0-9]+(?:[-.][A-Za-z0-9.]+)?$`)
	shaPattern     = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
)

// Config is the complete ghrd configuration file.
type Config struct {
	GitHub  GitHubConfig  `toml:"github"`
	Runner  RunnerConfig  `toml:"runner"`
	GPU     GPUConfig     `toml:"gpu"`
	Docker  DockerConfig  `toml:"docker"`
	Service ServiceConfig `toml:"service"`
	Network NetworkConfig `toml:"network"`

	Path string `toml:"-"`
}

// GitHubConfig identifies the organization and API credentials.
type GitHubConfig struct {
	Organization string `toml:"organization"`
	Token        string `toml:"token"`
	APIURL       string `toml:"api_url"`
	WebURL       string `toml:"web_url"`
	APIVersion   string `toml:"api_version"`
}

// RunnerConfig controls the runner package and registration defaults.
type RunnerConfig struct {
	Version        string   `toml:"version"`
	InstallDir     string   `toml:"install_dir"`
	WorkFolder     string   `toml:"work_folder"`
	ToolCache      string   `toml:"tool_cache"`
	ExtraLabels    []string `toml:"extra_labels"`
	DownloadURL    string   `toml:"download_url"`
	DownloadSHA256 string   `toml:"download_sha256"`
}

// GPUConfig controls NVIDIA detection and labels.
type GPUConfig struct {
	Enabled   bool `toml:"enabled"`
	Require   bool `toml:"require"`
	AddLabels bool `toml:"add_labels"`
}

// DockerConfig controls optional Docker resources managed by ghrd.
type DockerConfig struct {
	SharedBuilder string `toml:"shared_builder"`
}

// ServiceConfig controls systemd integration.
type ServiceConfig struct {
	Scope         string `toml:"scope"`
	EnableOnStart bool   `toml:"enable_on_start"`
	StartTimeout  string `toml:"start_timeout"`
	StopTimeout   string `toml:"stop_timeout"`
}

// NetworkConfig controls HTTP timeouts and the optional outbound proxy.
type NetworkConfig struct {
	Timeout         string `toml:"timeout"`
	DownloadTimeout string `toml:"download_timeout"`
	Proxy           string `toml:"proxy"`
}

// Defaults returns configuration defaults for the current machine and user.
func Defaults() Config {
	installDir := defaultInstallDir()
	return Config{
		GitHub: GitHubConfig{
			APIURL:     DefaultAPIURL,
			WebURL:     DefaultWebURL,
			APIVersion: DefaultAPIVersion,
		},
		Runner: RunnerConfig{
			Version:    DefaultRunnerVer,
			InstallDir: installDir,
			WorkFolder: "_work",
			ToolCache:  filepath.Join(installDir, "tool-cache"),
		},
		GPU: GPUConfig{
			Enabled:   true,
			AddLabels: true,
		},
		Service: ServiceConfig{
			Scope:        "auto",
			StartTimeout: DefaultStartTimeout.String(),
			StopTimeout:  DefaultStopTimeout.String(),
		},
		Network: NetworkConfig{
			Timeout:         DefaultAPITimeout.String(),
			DownloadTimeout: DefaultDownloadTimeout.String(),
		},
	}
}

// Load reads and validates a TOML configuration file.
func Load(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("configuration path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve configuration path: %w", err)
	}
	cfg := Defaults()
	meta, err := toml.DecodeFile(abs, &cfg)
	if err != nil {
		return nil, fmt.Errorf("read configuration %s: %w", abs, err)
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, 0, len(undecoded))
		for _, key := range undecoded {
			keys = append(keys, key.String())
		}
		return nil, fmt.Errorf("unknown configuration keys: %s", strings.Join(keys, ", "))
	}
	cfg.Path = abs
	if err := cfg.finalize(filepath.Dir(abs), meta.IsDefined("runner", "tool_cache")); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) finalize(baseDir string, toolCacheDefined bool) error {
	c.GitHub.Organization = strings.TrimSpace(c.GitHub.Organization)
	c.GitHub.Token = strings.TrimSpace(c.GitHub.Token)
	c.GitHub.APIURL = strings.TrimRight(strings.TrimSpace(c.GitHub.APIURL), "/")
	c.GitHub.WebURL = strings.TrimRight(strings.TrimSpace(c.GitHub.WebURL), "/")
	c.GitHub.APIVersion = strings.TrimSpace(c.GitHub.APIVersion)
	c.Runner.Version = strings.TrimSpace(c.Runner.Version)
	c.Runner.WorkFolder = strings.TrimSpace(c.Runner.WorkFolder)
	c.Runner.ToolCache = strings.TrimSpace(c.Runner.ToolCache)
	c.Runner.DownloadSHA256 = strings.ToLower(strings.TrimSpace(c.Runner.DownloadSHA256))
	c.Docker.SharedBuilder = strings.TrimSpace(c.Docker.SharedBuilder)
	c.Service.Scope = strings.ToLower(strings.TrimSpace(c.Service.Scope))
	c.Network.Proxy = strings.TrimSpace(c.Network.Proxy)

	if c.Runner.DownloadURL == "" {
		c.Runner.DownloadURL = defaultDownloadURL(c.Runner.Version)
	}
	c.Runner.DownloadURL = strings.ReplaceAll(c.Runner.DownloadURL, "{version}", c.Runner.Version)

	expanded, err := expandPath(c.Runner.InstallDir, baseDir)
	if err != nil {
		return fmt.Errorf("runner.install_dir: %w", err)
	}
	c.Runner.InstallDir = expanded
	if !toolCacheDefined {
		c.Runner.ToolCache = filepath.Join(c.Runner.InstallDir, "tool-cache")
	}
	if c.Runner.ToolCache != "" {
		expandedToolCache, err := expandPath(c.Runner.ToolCache, baseDir)
		if err != nil {
			return fmt.Errorf("runner.tool_cache: %w", err)
		}
		c.Runner.ToolCache = expandedToolCache
	}
	if c.Service.Scope == "" {
		c.Service.Scope = "auto"
	}
	return c.Validate()
}

func defaultDownloadURL(version string) string {
	return fmt.Sprintf("https://github.com/actions/runner/releases/download/v%s/actions-runner-linux-x64-%s.tar.gz", version, version)
}

// Validate checks configuration values that do not require network access.
func (c *Config) Validate() error {
	if !orgPattern.MatchString(c.GitHub.Organization) {
		return fmt.Errorf("github.organization must be a valid organization login")
	}
	if c.GitHub.APIURL == "" {
		return fmt.Errorf("github.api_url must not be empty")
	}
	if err := validateHTTPURL("github.api_url", c.GitHub.APIURL); err != nil {
		return err
	}
	if c.GitHub.WebURL == "" {
		return fmt.Errorf("github.web_url must not be empty")
	}
	if err := validateHTTPURL("github.web_url", c.GitHub.WebURL); err != nil {
		return err
	}
	if c.GitHub.APIVersion == "" {
		return fmt.Errorf("github.api_version must not be empty")
	}
	if c.Runner.Version == "" || !versionPattern.MatchString(c.Runner.Version) {
		return fmt.Errorf("runner.version must be a release version such as %s", DefaultRunnerVer)
	}
	if c.Runner.DownloadURL == "" {
		return fmt.Errorf("runner.download_url must not be empty")
	}
	if err := validateHTTPURL("runner.download_url", c.Runner.DownloadURL); err != nil {
		return err
	}
	if c.Runner.DownloadSHA256 != "" && !shaPattern.MatchString(c.Runner.DownloadSHA256) {
		return fmt.Errorf("runner.download_sha256 must contain exactly 64 hexadecimal characters")
	}
	if c.Runner.InstallDir == "" || !filepath.IsAbs(c.Runner.InstallDir) {
		return fmt.Errorf("runner.install_dir must be an absolute path")
	}
	if strings.ContainsAny(c.Runner.InstallDir, "\x00\n\r") {
		return fmt.Errorf("runner.install_dir contains invalid characters")
	}
	if c.Runner.WorkFolder == "" {
		return fmt.Errorf("runner.work_folder must not be empty")
	}
	if strings.ContainsRune(c.Runner.WorkFolder, 0) {
		return fmt.Errorf("runner.work_folder contains invalid characters")
	}
	if c.Runner.ToolCache != "" {
		if !filepath.IsAbs(c.Runner.ToolCache) {
			return fmt.Errorf("runner.tool_cache must be an absolute path or empty to disable")
		}
		if strings.ContainsAny(c.Runner.ToolCache, "\x00\n\r") {
			return fmt.Errorf("runner.tool_cache contains invalid characters")
		}
	}
	for _, label := range c.Runner.ExtraLabels {
		if !labelPattern.MatchString(label) {
			return fmt.Errorf("runner.extra_labels contains invalid label %q", label)
		}
	}
	if c.Docker.SharedBuilder != "" && !builderPattern.MatchString(c.Docker.SharedBuilder) {
		return fmt.Errorf("docker.shared_builder must be a valid Docker Buildx builder name (letters, digits, _, ., -)")
	}
	switch c.Service.Scope {
	case "auto", "system", "user":
	default:
		return fmt.Errorf("service.scope must be auto, system, or user")
	}
	if _, err := c.APIHTTPTimeout(); err != nil {
		return err
	}
	if _, err := c.StartTimeout(); err != nil {
		return err
	}
	if _, err := c.StopTimeout(); err != nil {
		return err
	}
	if _, err := c.DownloadTimeout(); err != nil {
		return err
	}
	if _, err := c.ProxyURL(); err != nil {
		return err
	}
	if c.GPU.Require && !c.GPU.Enabled {
		return fmt.Errorf("gpu.require cannot be true when gpu.enabled is false")
	}
	return nil
}

// ValidateGitHub additionally requires an organization token.
func (c *Config) ValidateGitHub() error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.GitHub.Token == "" {
		return fmt.Errorf("github.token must be set")
	}
	return nil
}

func validateHTTPURL(name, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s is not a valid URL: %w", name, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%s must use http or https", name)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%s must include a host", name)
	}
	return nil
}

func expandPath(value, baseDir string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("path is empty")
	}
	if value == "~" || strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if value == "~" {
			value = home
		} else {
			value = filepath.Join(home, value[2:])
		}
	}
	value = os.ExpandEnv(value)
	if !filepath.IsAbs(value) {
		value = filepath.Join(baseDir, value)
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path: %w", err)
	}
	return filepath.Clean(abs), nil
}

// ServiceScope resolves the configured systemd scope.
func (c *Config) ServiceScope() string {
	if c.Service.Scope == "auto" {
		if IsRoot() {
			return "system"
		}
		return "user"
	}
	return c.Service.Scope
}

// StateFile is the managed local state path.
func (c *Config) StateFile() string {
	return filepath.Join(c.Runner.InstallDir, "state.json")
}

// RunnerRoot is the directory that holds per-runner instances.
func (c *Config) RunnerRoot() string {
	return filepath.Join(c.Runner.InstallDir, "runners")
}

// PackageRoot is the directory that holds shared immutable runner packages.
func (c *Config) PackageRoot() string {
	return filepath.Join(c.Runner.InstallDir, "packages")
}

// CacheRoot is the directory used for downloaded archives.
func (c *Config) CacheRoot() string {
	return filepath.Join(c.Runner.InstallDir, "cache")
}

// APIHTTPTimeout returns the configured GitHub API timeout.
func (c *Config) APIHTTPTimeout() (time.Duration, error) {
	return parseDuration("network.timeout", c.Network.Timeout, DefaultAPITimeout)
}

// StartTimeout returns the configured service start timeout.
func (c *Config) StartTimeout() (time.Duration, error) {
	return parseDuration("service.start_timeout", c.Service.StartTimeout, DefaultStartTimeout)
}

// StopTimeout returns the configured service stop timeout.
func (c *Config) StopTimeout() (time.Duration, error) {
	return parseDuration("service.stop_timeout", c.Service.StopTimeout, DefaultStopTimeout)
}

// DownloadTimeout returns the configured runner download timeout.
func (c *Config) DownloadTimeout() (time.Duration, error) {
	return parseDuration("network.download_timeout", c.Network.DownloadTimeout, DefaultDownloadTimeout)
}

// ProxyURL returns the configured outbound HTTP proxy, or nil when none is set.
func (c *Config) ProxyURL() (*url.URL, error) {
	raw := strings.TrimSpace(c.Network.Proxy)
	if raw == "" {
		return nil, nil
	}
	if err := validateHTTPURL("network.proxy", raw); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("network.proxy is not a valid URL: %w", err)
	}
	return parsed, nil
}

func parseDuration(name, value string, fallback time.Duration) (time.Duration, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s is not a valid duration: %w", name, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("%s must be positive", name)
	}
	return duration, nil
}
