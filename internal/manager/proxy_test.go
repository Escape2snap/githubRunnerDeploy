package manager

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"example.com/ghrd/internal/config"
	"example.com/ghrd/internal/state"
)

func TestSpecIncludesProxy(t *testing.T) {
	cfg := &config.Config{
		Runner:  config.RunnerConfig{InstallDir: t.TempDir(), ToolCache: "/var/lib/ghrd/tool-cache"},
		Network: config.NetworkConfig{Proxy: "http://127.0.0.1:7890"},
	}
	m := &Manager{cfg: cfg}
	spec := m.spec(state.Runner{Name: "example-org-runner-0123abcd-ac1d"})
	if spec.Proxy != cfg.Network.Proxy {
		t.Fatalf("proxy = %q, want %q", spec.Proxy, cfg.Network.Proxy)
	}
}

func TestWithProxyEnvOverridesExistingProxyVariables(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"HTTP_PROXY=http://old:1",
		"https_proxy=http://old:2",
		"NO_PROXY=localhost",
	}
	got := withProxyEnv(base, "http://127.0.0.1:7890")
	want := []string{
		"PATH=/usr/bin",
		"NO_PROXY=localhost",
		"HTTP_PROXY=http://127.0.0.1:7890",
		"HTTPS_PROXY=http://127.0.0.1:7890",
		"http_proxy=http://127.0.0.1:7890",
		"https_proxy=http://127.0.0.1:7890",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	if unchanged := withProxyEnv(base, "  "); !reflect.DeepEqual(unchanged, base) {
		t.Fatalf("empty proxy changed env: %v", unchanged)
	}
}

func TestHTTPClientUsesConfiguredProxy(t *testing.T) {
	var requestHost string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestHost = r.URL.Host
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total_count":0,"runners":[]}`))
	}))
	defer proxy.Close()
	m := &Manager{cfg: &config.Config{Network: config.NetworkConfig{Proxy: proxy.URL}}}
	client, err := m.httpClient(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, "http://api.example.invalid/orgs/example-org/actions/runners", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request through proxy failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if requestHost != "api.example.invalid" {
		t.Fatalf("proxy saw host %q, want api.example.invalid", requestHost)
	}
}

func TestHTTPClientWithoutProxyUsesDefaultTransport(t *testing.T) {
	m := &Manager{cfg: &config.Config{}}
	client, err := m.httpClient(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if client.Transport != nil {
		t.Fatalf("transport = %#v, want nil for default transport", client.Transport)
	}
}
