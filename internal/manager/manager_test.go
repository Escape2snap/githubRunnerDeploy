package manager

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"example.com/ghrd/internal/config"
	"example.com/ghrd/internal/state"
)

func TestMergeLabels(t *testing.T) {
	got := mergeLabels("ghrd", "gpu", "GPU", "", "fast")
	if len(got) != 3 {
		t.Fatalf("labels = %v", got)
	}
	if got[0] != "ghrd" || got[1] != "gpu" || got[2] != "fast" {
		t.Fatalf("labels = %v", got)
	}
}

func TestSortedByNewest(t *testing.T) {
	now := time.Now()
	runners := []state.Runner{
		{Name: "a", CreatedAt: now.Add(-time.Hour)},
		{Name: "b", CreatedAt: now},
		{Name: "c", CreatedAt: now.Add(-time.Minute)},
	}
	sorted := sortedByNewest(runners)
	if sorted[0].Name != "b" || sorted[1].Name != "c" || sorted[2].Name != "a" {
		t.Fatalf("sorted = %+v", sorted)
	}
	if runners[0].Name != "a" {
		t.Fatal("input slice was reordered")
	}
}

func TestTailText(t *testing.T) {
	if got := tailText("  hello  ", 10); got != "hello" {
		t.Fatalf("tail = %q", got)
	}
	if got := tailText("abcdef", 3); got != "def" {
		t.Fatalf("tail = %q", got)
	}
}

func TestAppendCleanupError(t *testing.T) {
	err := appendCleanupError(testError("operation"), testError("cleanup"))
	if !strings.Contains(err.Error(), "operation") || !strings.Contains(err.Error(), "cleanup") {
		t.Fatalf("error = %v", err)
	}
	if appendCleanupError(testError("operation"), nil).Error() != "operation" {
		t.Fatal("nil cleanup changed error")
	}
}

func TestEnsureToolCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared", "tool-cache")
	m := &Manager{cfg: &config.Config{Runner: config.RunnerConfig{ToolCache: path}}}
	if err := m.ensureToolCache(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o700) {
		t.Fatalf("tool cache dir mode = %v, want directory 0700", info.Mode())
	}
	if err := m.ensureToolCache(); err != nil {
		t.Fatalf("second ensure failed: %v", err)
	}
}

func TestEnsureToolCacheDisabled(t *testing.T) {
	m := &Manager{cfg: &config.Config{}}
	if err := m.ensureToolCache(); err != nil {
		t.Fatal(err)
	}
}

func TestSpecIncludesSharedToolCache(t *testing.T) {
	cfg := &config.Config{
		Runner: config.RunnerConfig{InstallDir: t.TempDir(), ToolCache: "/var/lib/ghrd/tool-cache"},
		Docker: config.DockerConfig{SharedBuilder: "ghrd-shared"},
	}
	m := &Manager{cfg: cfg}
	runner := state.Runner{Name: "example-org-runner-0123abcd-ac1d"}
	spec := m.spec(runner)
	if want := filepath.Join(cfg.RunnerRoot(), runner.Name); spec.WorkingDir != want {
		t.Fatalf("working dir = %q, want %q", spec.WorkingDir, want)
	}
	if spec.ToolCache != cfg.Runner.ToolCache {
		t.Fatalf("tool cache = %q, want %q", spec.ToolCache, cfg.Runner.ToolCache)
	}
	if spec.BuildxBuilder != cfg.Docker.SharedBuilder {
		t.Fatalf("buildx builder = %q, want %q", spec.BuildxBuilder, cfg.Docker.SharedBuilder)
	}
}

func TestEnsureSharedBuilderDisabled(t *testing.T) {
	m := &Manager{cfg: &config.Config{}}
	if err := m.ensureSharedBuilder(context.Background()); err != nil {
		t.Fatal(err)
	}
}

type testError string

func (e testError) Error() string { return string(e) }
