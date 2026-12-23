package docker

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDetectNotInstalled(t *testing.T) {
	info := detect(context.Background(),
		func(string) (string, error) { return "", errors.New("not found") },
		func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("must not run") },
	)
	if info.Installed || info.Available {
		t.Fatalf("info = %+v", info)
	}
	if info.Err != "docker was not found" {
		t.Fatalf("error = %q", info.Err)
	}
}

func TestDetectAvailable(t *testing.T) {
	called := false
	info := detect(context.Background(),
		func(name string) (string, error) {
			if name != "docker" {
				t.Fatalf("name = %q", name)
			}
			return "/usr/bin/docker", nil
		},
		func(_ context.Context, path string, args ...string) ([]byte, error) {
			called = true
			if path != "/usr/bin/docker" {
				t.Fatalf("path = %q", path)
			}
			if len(args) != 3 || args[0] != "version" || args[1] != "--format" || args[2] != "{{.Server.Version}}" {
				t.Fatalf("args = %v", args)
			}
			return []byte("27.5.1\n"), nil
		},
	)
	if !called {
		t.Fatal("docker command was not called")
	}
	if !info.Installed || !info.Available || info.Version != "27.5.1" {
		t.Fatalf("info = %+v", info)
	}
}

func TestDetectDaemonUnavailable(t *testing.T) {
	info := detect(context.Background(),
		func(string) (string, error) { return "/usr/bin/docker", nil },
		func(context.Context, string, ...string) ([]byte, error) {
			return []byte("Cannot connect to the Docker daemon"), errors.New("exit status 1")
		},
	)
	if !info.Installed || info.Available {
		t.Fatalf("info = %+v", info)
	}
	if info.Err != "Cannot connect to the Docker daemon" {
		t.Fatalf("error = %q", info.Err)
	}
}

func TestDetectUsesServerVersionLine(t *testing.T) {
	info := detect(context.Background(),
		func(string) (string, error) { return "/usr/bin/docker", nil },
		func(context.Context, string, ...string) ([]byte, error) {
			return []byte("WARNING: client configuration is deprecated\n27.5.1\n"), nil
		},
	)
	if !info.Available || info.Version != "27.5.1" {
		t.Fatalf("info = %+v", info)
	}
}

func TestSummary(t *testing.T) {
	if got := (Info{Available: true, Version: "27.5.1"}).Summary(); got != "available (27.5.1)" {
		t.Fatalf("summary = %q", got)
	}
	if got := (Info{Installed: true}).Summary(); got != "installed but daemon unavailable" {
		t.Fatalf("summary = %q", got)
	}
	if got := (Info{}).Summary(); got != "not installed" {
		t.Fatalf("summary = %q", got)
	}
}

func TestEnsureBuilderCreatesWhenMissing(t *testing.T) {
	var calls [][]string
	err := ensureBuilder(context.Background(), "ghrd-shared",
		func(string) (string, error) { return "/usr/bin/docker", nil },
		func(_ context.Context, path string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{path}, args...))
			if len(args) >= 3 && args[1] == "inspect" && args[2] == "ghrd-shared" && (len(args) == 3 || args[3] == "--bootstrap") {
				if len(args) == 3 {
					return []byte("ERROR: no builder \"ghrd-shared\" found"), errors.New("exit status 1")
				}
			}
			if len(args) >= 2 && args[1] == "create" {
				return []byte("Name: ghrd-shared"), nil
			}
			return nil, errors.New("unexpected docker call")
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0][1] != "buildx" || calls[0][2] != "inspect" ||
		calls[1][2] != "create" || calls[1][3] != "--name" || calls[1][4] != "ghrd-shared" {
		t.Fatalf("calls = %v", calls)
	}
}

func TestEnsureBuilderReusesExisting(t *testing.T) {
	var calls int
	err := ensureBuilder(context.Background(), "ghrd-shared",
		func(string) (string, error) { return "/usr/bin/docker", nil },
		func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls++
			if len(args) == 3 && args[1] == "inspect" {
				return []byte("Name: ghrd-shared"), nil
			}
			if len(args) == 4 && args[1] == "inspect" && args[2] == "--bootstrap" && args[3] == "ghrd-shared" {
				return []byte("Name: ghrd-shared"), nil
			}
			return nil, errors.New("unexpected docker call")
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (inspect + inspect --bootstrap)", calls)
	}
}

func TestEnsureBuilderErrors(t *testing.T) {
	if err := ensureBuilder(context.Background(), "",
		func(string) (string, error) { return "", errors.New("must not run") },
		func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("must not run") },
	); err != nil {
		t.Fatalf("empty builder: %v", err)
	}
	err := ensureBuilder(context.Background(), "ghrd-shared",
		func(string) (string, error) { return "", errors.New("not found") },
		func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("must not run") },
	)
	if err == nil || !strings.Contains(err.Error(), "docker was not found") {
		t.Fatalf("error = %v", err)
	}
	err = ensureBuilder(context.Background(), "ghrd-shared",
		func(string) (string, error) { return "/usr/bin/docker", nil },
		func(context.Context, string, ...string) ([]byte, error) {
			return []byte("failed to boot builder"), errors.New("exit status 1")
		},
	)
	if err == nil || !strings.Contains(err.Error(), "create Docker Buildx builder ghrd-shared") ||
		!strings.Contains(err.Error(), "failed to boot builder") {
		t.Fatalf("error = %v", err)
	}
}
