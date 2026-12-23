// Package docker checks whether a usable Docker daemon is available.
package docker

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const checkTimeout = 5 * time.Second
const builderTimeout = 2 * time.Minute

// Info is the result of a Docker availability check.
type Info struct {
	Installed bool
	Available bool
	Version   string
	Path      string
	Err       string
}

type lookPathFunc func(string) (string, error)
type runFunc func(context.Context, string, ...string) ([]byte, error)

// Detect checks for the docker CLI and a reachable daemon.
func Detect(ctx context.Context) Info {
	if ctx == nil {
		ctx = context.Background()
	}
	return detect(ctx, exec.LookPath, func(ctx context.Context, path string, args ...string) ([]byte, error) {
		command := exec.CommandContext(ctx, path, args...)
		return command.CombinedOutput()
	})
}

func detect(ctx context.Context, lookPath lookPathFunc, run runFunc) Info {
	path, err := lookPath("docker")
	if err != nil {
		return Info{Err: "docker was not found"}
	}
	checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	output, err := run(checkCtx, path, "version", "--format", "{{.Server.Version}}")
	version := lastLine(output)
	if err != nil {
		if checkCtx.Err() == context.DeadlineExceeded {
			return Info{Installed: true, Path: path, Err: "docker check timed out"}
		}
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return Info{Installed: true, Path: path, Err: truncate(message, 500)}
	}
	if version == "" {
		return Info{Installed: true, Path: path, Err: "docker returned an empty server version"}
	}
	return Info{Installed: true, Available: true, Version: version, Path: path}
}

// EnsureBuilder makes sure a named docker-container Buildx builder exists and
// is bootstrapped. It never removes the builder or its state volume, so layers
// cached by one runner remain available to all runners on this host.
func EnsureBuilder(ctx context.Context, name string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	return ensureBuilder(ctx, name, exec.LookPath, func(ctx context.Context, path string, args ...string) ([]byte, error) {
		command := exec.CommandContext(ctx, path, args...)
		return command.CombinedOutput()
	})
}

func ensureBuilder(ctx context.Context, name string, lookPath lookPathFunc, run runFunc) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	path, err := lookPath("docker")
	if err != nil {
		return fmt.Errorf("docker was not found")
	}
	checkCtx, cancel := context.WithTimeout(ctx, builderTimeout)
	defer cancel()

	_, inspectErr := run(checkCtx, path, "buildx", "inspect", name)
	if inspectErr == nil {
		output, bootstrapErr := run(checkCtx, path, "buildx", "inspect", "--bootstrap", name)
		if bootstrapErr == nil {
			return nil
		}
		return fmt.Errorf("bootstrap Docker Buildx builder %s: %s", name, commandMessage(output, bootstrapErr))
	}

	output, createErr := run(checkCtx, path, "buildx", "create", "--name", name, "--driver", "docker-container", "--bootstrap")
	if createErr != nil {
		return fmt.Errorf("create Docker Buildx builder %s: %s", name, commandMessage(output, createErr))
	}
	return nil
}

func commandMessage(output []byte, err error) string {
	message := strings.TrimSpace(string(output))
	if message == "" && err != nil {
		message = err.Error()
	}
	return truncate(message, 500)
}

func lastLine(output []byte) string {
	text := strings.TrimSpace(string(output))
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(strings.TrimSuffix(lines[index], "\r"))
		if line != "" {
			return line
		}
	}
	return ""
}

func truncate(value string, max int) string {
	value = strings.TrimSpace(value)
	value = strings.Join(strings.Fields(value), " ")
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}

// Summary returns a short human-readable status.
func (i Info) Summary() string {
	switch {
	case i.Available:
		return fmt.Sprintf("available (%s)", i.Version)
	case i.Installed:
		return "installed but daemon unavailable"
	default:
		return "not installed"
	}
}
