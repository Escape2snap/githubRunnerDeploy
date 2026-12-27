package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"example.com/ghrd/internal/config"
	"example.com/ghrd/internal/github"
	"example.com/ghrd/internal/service"
	"example.com/ghrd/internal/state"
)

const (
	testRunnerA = "example-org-runner-0123abcd-aaaa"
	testRunnerB = "example-org-runner-0123abcd-bbbb"
	testRunnerC = "example-org-runner-0123abcd-cccc"
)

type fakeService struct {
	active    map[string]string
	ensured   []string
	started   []string
	stopped   []string
	restarted []string
	removed   []string
	enabled   []string
}

func newFakeService(active map[string]string) *fakeService {
	copyOfActive := make(map[string]string, len(active))
	for name, status := range active {
		copyOfActive[name] = status
	}
	return &fakeService{active: copyOfActive}
}

func (f *fakeService) Scope() string { return "user" }

func (f *fakeService) Available() error { return nil }

func (f *fakeService) Ensure(spec service.Spec) error {
	f.ensured = append(f.ensured, spec.Name)
	return nil
}

func (f *fakeService) Remove(name string) error {
	f.removed = append(f.removed, name)
	delete(f.active, name)
	return nil
}

func (f *fakeService) Start(_ context.Context, name string) error {
	f.started = append(f.started, name)
	f.active[name] = "active"
	return nil
}

func (f *fakeService) Stop(_ context.Context, name string) error {
	f.stopped = append(f.stopped, name)
	f.active[name] = "inactive"
	return nil
}

func (f *fakeService) Restart(_ context.Context, name string) error {
	f.restarted = append(f.restarted, name)
	f.active[name] = "active"
	return nil
}

func (f *fakeService) Enable(_ context.Context, name string) error {
	f.enabled = append(f.enabled, name)
	return nil
}

func (f *fakeService) Disable(context.Context, string) error { return nil }

func (f *fakeService) Active(_ context.Context, name string) (string, error) {
	if status, ok := f.active[name]; ok {
		return status, nil
	}
	return "not-found", nil
}

func (f *fakeService) Enabled(context.Context, string) (string, error) {
	return "disabled", nil
}

func lifecycleRunners() []state.Runner {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return []state.Runner{
		{Name: testRunnerA, CreatedAt: base.Add(-2 * time.Hour)},
		{Name: testRunnerB, CreatedAt: base.Add(-time.Hour)},
		{Name: testRunnerC, CreatedAt: base},
	}
}

func allRunnerStatus(status string) map[string]string {
	return map[string]string{testRunnerA: status, testRunnerB: status, testRunnerC: status}
}

func newLifecycleManager(t *testing.T, runners []state.Runner, active map[string]string, remote []github.Runner) (*Manager, *fakeService, *bytes.Buffer) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/orgs/example-org/actions/runners" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": len(remote),
				"runners":     remote,
			})
			return
		}
		http.Error(w, "unexpected API request", http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	cfg := config.Defaults()
	cfg.GitHub.Organization = "example-org"
	cfg.GitHub.Token = "test-token"
	cfg.GitHub.APIURL = server.URL
	cfg.Runner.InstallDir = t.TempDir()
	cfg.Runner.ToolCache = ""
	cfg.Runner.DownloadURL = "https://example.test/actions-runner.tar.gz"
	cfg.GPU.Enabled = false
	cfg.GPU.AddLabels = false
	for _, runner := range runners {
		dir := filepath.Join(cfg.RunnerRoot(), runner.Name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	svc := newFakeService(active)
	out := &bytes.Buffer{}
	m := &Manager{
		cfg:     &cfg,
		out:     out,
		errOut:  &bytes.Buffer{},
		version: "test",
		service: svc,
		store:   state.NewStore(cfg.Runner.InstallDir),
	}
	if err := m.store.Save(&state.State{Runners: runners}); err != nil {
		t.Fatal(err)
	}
	return m, svc, out
}

func TestValidateSelection(t *testing.T) {
	if err := validateSelection(Selection{Kind: SelectCount, Count: 2}); err != nil {
		t.Fatalf("valid count: %v", err)
	}
	if err := validateSelection(Selection{Kind: SelectAll}); err != nil {
		t.Fatalf("valid all: %v", err)
	}
	if err := validateSelection(Selection{Kind: SelectNames, Names: []string{testRunnerA}}); err != nil {
		t.Fatalf("valid names: %v", err)
	}
	invalid := []Selection{
		{},
		{Kind: SelectCount, Count: 0},
		{Kind: SelectCount, Count: 2, Names: []string{testRunnerA}},
		{Kind: SelectAll, Count: 1},
		{Kind: SelectAll, Names: []string{testRunnerA}},
		{Kind: SelectNames},
		{Kind: SelectNames, Count: 1, Names: []string{testRunnerA}},
		{Kind: SelectNames, Names: []string{testRunnerA, testRunnerA}},
	}
	for _, selection := range invalid {
		if err := validateSelection(selection); err == nil {
			t.Fatalf("expected invalid selection: %+v", selection)
		}
	}
}

func TestStartCountOnlyStartsUntilTarget(t *testing.T) {
	active := map[string]string{testRunnerA: "active", testRunnerB: "inactive", testRunnerC: "inactive"}
	m, svc, out := newLifecycleManager(t, lifecycleRunners(), active, nil)
	if err := m.Start(context.Background(), Selection{Kind: SelectCount, Count: 2}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerC}; !reflect.DeepEqual(svc.started, want) {
		t.Fatalf("started = %v, want %v", svc.started, want)
	}
	if svc.active[testRunnerB] == "active" || svc.active[testRunnerA] != "active" || svc.active[testRunnerC] != "active" {
		t.Fatalf("active = %v", svc.active)
	}
	if want := []string{testRunnerC, testRunnerB, testRunnerA}; !reflect.DeepEqual(svc.ensured, want) {
		t.Fatalf("ensured = %v, want newest-first %v", svc.ensured, want)
	}
	current, err := m.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Runners) != 3 {
		t.Fatalf("registered = %d, want 3", len(current.Runners))
	}
	if !strings.Contains(out.String(), "2 runner(s) active (target 2, registered 3)") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestStartTargetCoveredDoesNotStopRunners(t *testing.T) {
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), nil)
	if err := m.Start(context.Background(), Selection{Kind: SelectCount, Count: 1}); err != nil {
		t.Fatal(err)
	}
	if len(svc.started) != 0 || len(svc.stopped) != 0 {
		t.Fatalf("started = %v stopped = %v", svc.started, svc.stopped)
	}
	if len(svc.ensured) != 3 {
		t.Fatalf("ensured = %v, want all existing units refreshed", svc.ensured)
	}
}

func TestStartByNameStartsOnlyRequestedRunner(t *testing.T) {
	active := map[string]string{testRunnerA: "active", testRunnerB: "inactive", testRunnerC: "inactive"}
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), active, nil)
	if err := m.Start(context.Background(), Selection{Kind: SelectNames, Names: []string{testRunnerB}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerB}; !reflect.DeepEqual(svc.started, want) {
		t.Fatalf("started = %v, want %v", svc.started, want)
	}
	if want := []string{testRunnerB}; !reflect.DeepEqual(svc.ensured, want) {
		t.Fatalf("ensured = %v, want %v", svc.ensured, want)
	}
}

func TestStartRejectsAll(t *testing.T) {
	m, _, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("inactive"), nil)
	if err := m.Start(context.Background(), Selection{Kind: SelectAll}); err == nil {
		t.Fatal("expected error")
	}
}

func TestStopCountStopsNewestActiveAndKeepsRegistrations(t *testing.T) {
	m, svc, out := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), nil)
	if err := m.Stop(context.Background(), Selection{Kind: SelectCount, Count: 1}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerC}; !reflect.DeepEqual(svc.stopped, want) {
		t.Fatalf("stopped = %v, want %v", svc.stopped, want)
	}
	if svc.active[testRunnerC] == "active" || svc.active[testRunnerA] != "active" || svc.active[testRunnerB] != "active" {
		t.Fatalf("active = %v", svc.active)
	}
	current, err := m.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Runners) != 3 {
		t.Fatalf("registered = %d, want 3", len(current.Runners))
	}
	if !strings.Contains(out.String(), "stopped "+testRunnerC+" (registration kept)") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestStopCountMoreThanActiveErrors(t *testing.T) {
	active := map[string]string{testRunnerA: "active", testRunnerB: "inactive", testRunnerC: "inactive"}
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), active, nil)
	err := m.Stop(context.Background(), Selection{Kind: SelectCount, Count: 2})
	if err == nil || !strings.Contains(err.Error(), "only 1 are running") {
		t.Fatalf("err = %v", err)
	}
	if len(svc.stopped) != 0 {
		t.Fatalf("stopped = %v", svc.stopped)
	}
}

func TestStopByNameAndAlreadyStopped(t *testing.T) {
	active := map[string]string{testRunnerA: "active", testRunnerB: "inactive", testRunnerC: "active"}
	m, svc, out := newLifecycleManager(t, lifecycleRunners(), active, nil)
	if err := m.Stop(context.Background(), Selection{Kind: SelectNames, Names: []string{testRunnerB, testRunnerC}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerC}; !reflect.DeepEqual(svc.stopped, want) {
		t.Fatalf("stopped = %v, want %v", svc.stopped, want)
	}
	if !strings.Contains(out.String(), testRunnerB+" is already stopped") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestStopAllStopsAllActive(t *testing.T) {
	active := map[string]string{testRunnerA: "active", testRunnerB: "inactive", testRunnerC: "active"}
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), active, nil)
	if err := m.Stop(context.Background(), Selection{Kind: SelectAll}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerC, testRunnerA}; !reflect.DeepEqual(svc.stopped, want) {
		t.Fatalf("stopped = %v, want %v", svc.stopped, want)
	}
}

func TestStopRefusesBusy(t *testing.T) {
	remote := []github.Runner{{Name: testRunnerC, Busy: true}}
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), remote)
	err := m.Stop(context.Background(), Selection{Kind: SelectCount, Count: 1})
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("err = %v", err)
	}
	if len(svc.stopped) != 0 {
		t.Fatalf("stopped = %v", svc.stopped)
	}
}

func TestRemoveCountDeletesNewestAndUpdatesState(t *testing.T) {
	m, svc, out := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), nil)
	if err := m.Remove(context.Background(), Selection{Kind: SelectCount, Count: 1}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerC}; !reflect.DeepEqual(svc.stopped, want) || !reflect.DeepEqual(svc.removed, want) {
		t.Fatalf("stopped = %v removed = %v, want %v", svc.stopped, svc.removed, want)
	}
	current, err := m.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Runners) != 2 || current.Find(testRunnerC) >= 0 {
		t.Fatalf("state = %+v", current.Runners)
	}
	if !strings.Contains(out.String(), "removed "+testRunnerC+" (remote runner id 0 deleted)") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestRemoveCountMoreThanManagedErrors(t *testing.T) {
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), nil)
	err := m.Remove(context.Background(), Selection{Kind: SelectCount, Count: 4})
	if err == nil || !strings.Contains(err.Error(), "only 3 are managed") {
		t.Fatalf("err = %v", err)
	}
	if len(svc.removed) != 0 {
		t.Fatalf("removed = %v", svc.removed)
	}
}

func TestRemoveByNameRemovesOnlyNamed(t *testing.T) {
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), nil)
	if err := m.Remove(context.Background(), Selection{Kind: SelectNames, Names: []string{testRunnerA}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerA}; !reflect.DeepEqual(svc.removed, want) {
		t.Fatalf("removed = %v, want %v", svc.removed, want)
	}
	current, err := m.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Runners) != 2 || current.Find(testRunnerA) >= 0 {
		t.Fatalf("state = %+v", current.Runners)
	}
}

func TestRestartAllIncludesStoppedAndKeepsState(t *testing.T) {
	active := map[string]string{testRunnerA: "active", testRunnerB: "inactive", testRunnerC: "active"}
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), active, nil)
	if err := m.Restart(context.Background(), Selection{Kind: SelectAll}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerC, testRunnerB, testRunnerA}; !reflect.DeepEqual(svc.restarted, want) {
		t.Fatalf("restarted = %v, want %v", svc.restarted, want)
	}
	if svc.active[testRunnerB] != "active" || len(svc.active) != 3 {
		t.Fatalf("active = %v", svc.active)
	}
	current, err := m.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Runners) != 3 {
		t.Fatalf("registered = %d", len(current.Runners))
	}
}

func TestRestartByNameOnlyRestartsNamed(t *testing.T) {
	it := []string{testRunnerB}
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), nil)
	if err := m.Restart(context.Background(), Selection{Kind: SelectNames, Names: it}); err != nil {
		t.Fatal(err)
	}
	if want := []string{testRunnerB}; !reflect.DeepEqual(svc.restarted, want) || !reflect.DeepEqual(svc.ensured, want) {
		t.Fatalf("restarted = %v ensured = %v, want %v", svc.restarted, svc.ensured, want)
	}
}

func TestRestartCountIsRejected(t *testing.T) {
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), nil)
	err := m.Restart(context.Background(), Selection{Kind: SelectCount, Count: 1})
	if err == nil || !strings.Contains(err.Error(), "not a runner count") {
		t.Fatalf("err = %v", err)
	}
	if len(svc.restarted) != 0 {
		t.Fatalf("restarted = %v", svc.restarted)
	}
}

func TestRestartRefusesBusy(t *testing.T) {
	remote := []github.Runner{{Name: testRunnerA, Busy: true}}
	m, svc, _ := newLifecycleManager(t, lifecycleRunners(), allRunnerStatus("active"), remote)
	err := m.Restart(context.Background(), Selection{Kind: SelectAll})
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("err = %v", err)
	}
	if len(svc.restarted) != 0 {
		t.Fatalf("restarted = %v", svc.restarted)
	}
}
