package state

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	empty, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Runners) != 0 || empty.Version != SchemaVersion {
		t.Fatalf("empty state = %+v", empty)
	}
	now := time.Now().UTC().Truncate(time.Second)
	value := &State{Runners: []Runner{{
		Name:      "example-org-runner-0123abcd-ac1d",
		ID:        42,
		CreatedAt: now,
		Version:   "2.338.2",
		Labels:    []string{"ghrd", "gpu"},
		GPUs:      []string{"NVIDIA RTX 4000"},
	}}}
	if err := store.Save(value); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Runners) != 1 {
		t.Fatalf("runners = %d", len(loaded.Runners))
	}
	if loaded.Runners[0].ID != 42 || !loaded.Runners[0].CreatedAt.Equal(now) {
		t.Fatalf("runner = %+v", loaded.Runners[0])
	}
	if loaded.UpdatedAt.IsZero() {
		t.Fatal("updated_at is zero")
	}
	if loaded.Find("example-org-runner-0123abcd-ac1d") != 0 {
		t.Fatal("Find failed")
	}
	if !loaded.RemoveName("example-org-runner-0123abcd-ac1d") {
		t.Fatal("RemoveName failed")
	}
	if loaded.Find("example-org-runner-0123abcd-ac1d") != -1 {
		t.Fatal("runner was not removed")
	}
}

func TestStoreRejectsInvalidState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	invalid := []string{
		`{"version":1,"runners":[{"name":"../bad","id":1}]}`,
		`{"version":99,"runners":[]}`,
		`{"version":1,"runners":[{"name":"example-org-runner-0123abcd-ac1d","id":1},{"name":"example-org-runner-0123abcd-ac1d","id":2}]}`,
	}
	for _, raw := range invalid {
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		store := NewStore(dir)
		if _, err := store.Load(); err == nil {
			t.Fatalf("expected error for %s", raw)
		}
	}
}

func TestSavePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits are not enforced on Windows")
	}
	dir := t.TempDir()
	store := NewStore(dir)
	if err := store.Save(&State{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("state permissions are too open: %o", info.Mode().Perm())
	}
	if strings.Contains(store.Path(), "/runners/") {
		t.Fatalf("unexpected state path: %s", store.Path())
	}
}
