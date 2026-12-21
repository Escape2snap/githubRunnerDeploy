package docker

import (
	"context"
	"errors"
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
