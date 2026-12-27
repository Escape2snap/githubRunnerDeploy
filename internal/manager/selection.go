package manager

import (
	"fmt"
	"strings"

	"example.com/ghrd/internal/state"
)

// SelectionKind describes how a lifecycle command selected managed runners.
type SelectionKind string

const (
	SelectCount SelectionKind = "count"
	SelectAll   SelectionKind = "all"
	SelectNames SelectionKind = "names"
)

// Selection identifies managed runners for a lifecycle command.
type Selection struct {
	Kind  SelectionKind
	Count int
	Names []string
}

func validateSelection(selection Selection) error {
	switch selection.Kind {
	case SelectCount:
		if selection.Count < 1 {
			return fmt.Errorf("runner count must be a positive integer")
		}
		if len(selection.Names) > 0 {
			return fmt.Errorf("runner count cannot be combined with runner names")
		}
	case SelectAll:
		if selection.Count != 0 || len(selection.Names) > 0 {
			return fmt.Errorf("all cannot be combined with a runner count or runner names")
		}
	case SelectNames:
		if selection.Count != 0 {
			return fmt.Errorf("runner names cannot be combined with a runner count")
		}
		if len(selection.Names) == 0 {
			return fmt.Errorf("runner names must not be empty")
		}
		seen := make(map[string]struct{}, len(selection.Names))
		for _, name := range selection.Names {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("runner name must not be empty")
			}
			if _, ok := seen[name]; ok {
				return fmt.Errorf("runner %q is listed more than once", name)
			}
			seen[name] = struct{}{}
		}
	default:
		return fmt.Errorf("invalid runner selection")
	}
	return nil
}

func selectNamed(current *state.State, names []string) ([]state.Runner, error) {
	selected := make([]state.Runner, 0, len(names))
	for _, name := range names {
		index := current.Find(name)
		if index < 0 {
			return nil, fmt.Errorf("no managed runner named %s", name)
		}
		selected = append(selected, current.Runners[index])
	}
	return selected, nil
}
