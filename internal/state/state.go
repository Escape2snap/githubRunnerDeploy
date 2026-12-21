package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"example.com/ghrd/internal/naming"
)

// SchemaVersion is the current local state version.
const SchemaVersion = 1

// Runner is one locally managed GitHub Actions runner.
type Runner struct {
	Name      string    `json:"name"`
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Version   string    `json:"version"`
	Labels    []string  `json:"labels,omitempty"`
	GPUs      []string  `json:"gpus,omitempty"`
}

// State is persisted at INSTALL_DIR/state.json.
type State struct {
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
	Runners   []Runner  `json:"runners"`
}

// Store loads and saves local state.
type Store struct {
	path string
}

// NewStore creates a store for one installation directory.
func NewStore(installDir string) *Store {
	return &Store{path: filepath.Join(installDir, "state.json")}
}

// Path returns the state file path.
func (s *Store) Path() string {
	return s.path
}

// Load reads state, returning an empty state when the file does not exist.
func (s *Store) Load() (*State, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return &State{Version: SchemaVersion}, nil
		}
		return nil, fmt.Errorf("read state %s: %w", s.path, err)
	}
	var value State
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("parse state %s: %w", s.path, err)
	}
	if value.Version == 0 {
		value.Version = SchemaVersion
	}
	if value.Version != SchemaVersion {
		return nil, fmt.Errorf("unsupported state version %d", value.Version)
	}
	seen := make(map[string]bool)
	for _, runner := range value.Runners {
		if !naming.IsValidName(runner.Name) {
			return nil, fmt.Errorf("state contains invalid runner name %q", runner.Name)
		}
		if runner.ID < 0 {
			return nil, fmt.Errorf("state contains invalid runner id for %s", runner.Name)
		}
		if seen[runner.Name] {
			return nil, fmt.Errorf("state contains duplicate runner %s", runner.Name)
		}
		seen[runner.Name] = true
	}
	return &value, nil
}

// Save writes state atomically with restrictive permissions.
func (s *Store) Save(value *State) error {
	if value == nil {
		return fmt.Errorf("state is nil")
	}
	value.Version = SchemaVersion
	value.UpdatedAt = time.Now().UTC()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary state file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("set state permissions: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return fmt.Errorf("write state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close state: %w", err)
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(s.path)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace state: %w", err)
	}
	return nil
}

// Find returns the index of a runner by name.
func (s *State) Find(name string) int {
	for index := range s.Runners {
		if s.Runners[index].Name == name {
			return index
		}
	}
	return -1
}

// RemoveName deletes a runner entry by name.
func (s *State) RemoveName(name string) bool {
	index := s.Find(name)
	if index < 0 {
		return false
	}
	s.Runners = append(s.Runners[:index], s.Runners[index+1:]...)
	return true
}
