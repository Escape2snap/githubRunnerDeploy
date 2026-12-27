package manager

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"

	"example.com/ghrd/internal/github"
)

// Status prints the managed runner table and current GitHub states.
func (m *Manager) Status(ctx context.Context) error {
	current, err := m.loadState()
	if err != nil {
		return err
	}
	if len(current.Runners) == 0 {
		fmt.Fprintln(m.out, "no managed runners")
		return nil
	}
	api, apiErr := m.githubClient()
	var remote []github.Runner
	if apiErr == nil {
		remote, apiErr = api.ListRunners(ctx)
		if apiErr != nil {
			apiErr = fmt.Errorf("list organization runners: %w", apiErr)
		}
	}
	remoteByName := make(map[string]github.Runner, len(remote))
	for _, runner := range remote {
		remoteByName[strings.ToLower(runner.Name)] = runner
	}

	writer := tabwriter.NewWriter(m.out, 0, 8, 2, ' ', 0)
	fmt.Fprintln(writer, "NAME\tGITHUB\tBUSY\tSERVICE\tBOOT\tGPU\tID")
	activeCount := 0
	for _, runner := range sortedByNewest(current.Runners) {
		githubState := "unknown"
		busy := "-"
		id := fmt.Sprintf("%d", runner.ID)
		if apiErr == nil {
			if found, ok := remoteByName[strings.ToLower(runner.Name)]; ok {
				githubState = defaultString(found.Status, "unknown")
				busy = "no"
				if found.Busy {
					busy = "yes"
				}
				if found.ID > 0 {
					id = fmt.Sprintf("%d", found.ID)
				}
			} else {
				githubState = "missing"
			}
		}
		active, err := m.service.Active(ctx, runner.Name)
		if err != nil {
			active = "error"
		} else if active == "active" {
			activeCount++
		}
		boot, err := m.service.Enabled(ctx, runner.Name)
		if err != nil {
			boot = "error"
		}
		gpuColumn := "no"
		if len(runner.GPUs) > 0 {
			gpuColumn = "yes"
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			runner.Name,
			githubState,
			busy,
			oneLine(active),
			oneLine(boot),
			gpuColumn,
			id,
		)
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	if apiErr != nil {
		fmt.Fprintf(m.out, "managed runners: %d; active: %d; organization state unavailable\n", len(current.Runners), activeCount)
		return apiErr
	}
	fmt.Fprintf(m.out, "managed runners: %d; active: %d; organization total: %d\n", len(current.Runners), activeCount, len(remote))
	return nil
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func oneLine(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return "-"
	}
	return value
}
