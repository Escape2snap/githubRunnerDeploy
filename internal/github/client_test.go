package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	client, err := New(Options{
		BaseURL:      server.URL,
		Organization: "example-org",
		Token:        "secret-token",
		APIVersion:   "2026-03-10",
		UserAgent:    "ghrd-test",
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestRegistrationToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			t.Errorf("method = %s", request.Method)
		}
		if request.URL.Path != "/orgs/example-org/actions/runners/registration-token" {
			t.Errorf("path = %s", request.URL.Path)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer secret-token" {
			t.Errorf("authorization = %q", got)
		}
		if got := request.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("accept = %q", got)
		}
		if got := request.Header.Get("X-GitHub-Api-Version"); got != "2026-03-10" {
			t.Errorf("api version = %q", got)
		}
		if got := request.Header.Get("User-Agent"); got != "ghrd-test" {
			t.Errorf("user agent = %q", got)
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"token":"registration-secret","expires_at":"2026-12-13T15:00:00Z"}`)
	}))
	defer server.Close()
	client := newTestClient(t, server)
	token, err := client.RegistrationToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if token.Token != "registration-secret" {
		t.Fatalf("token = %q", token.Token)
	}
	if token.ExpiresAt == "" {
		t.Fatal("missing expiry")
	}
}

func TestListRunnersPagination(t *testing.T) {
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			t.Errorf("method = %s", request.Method)
		}
		page := request.URL.Query().Get("page")
		pages = append(pages, page)
		if request.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q", request.URL.Query().Get("per_page"))
		}
		writer.Header().Set("Content-Type", "application/json")
		if page == "1" {
			runners := make([]Runner, 100)
			for index := range runners {
				runners[index] = Runner{ID: int64(index + 1), Name: fmt.Sprintf("runner-%d", index+1), Status: "online"}
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"total_count": 101, "runners": runners})
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"total_count": 101,
			"runners":     []Runner{{ID: 101, Name: "runner-101", Status: "offline"}},
		})
	}))
	defer server.Close()
	client := newTestClient(t, server)
	runners, err := client.ListRunners(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(runners) != 101 {
		t.Fatalf("len = %d", len(runners))
	}
	if len(pages) != 2 || pages[0] != "1" || pages[1] != "2" {
		t.Fatalf("pages = %v", pages)
	}
	if runners[100].Name != "runner-101" {
		t.Fatalf("last runner = %+v", runners[100])
	}
}

func TestGetAndDeleteRunner(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.Method {
		case http.MethodGet:
			if request.URL.Path != "/orgs/example-org/actions/runners/42" {
				t.Errorf("path = %s", request.URL.Path)
			}
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"id":42,"name":"runner","status":"online","busy":true}`)
		case http.MethodDelete:
			if request.URL.Path != "/orgs/example-org/actions/runners/42" {
				t.Errorf("path = %s", request.URL.Path)
			}
			writer.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("method = %s", request.Method)
		}
	}))
	defer server.Close()
	client := newTestClient(t, server)
	runner, err := client.GetRunner(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if runner.ID != 42 || !runner.Busy {
		t.Fatalf("runner = %+v", runner)
	}
	if err := client.DeleteRunner(context.Background(), 42); err != nil {
		t.Fatal(err)
	}
}

func TestNotFoundAndAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusForbidden)
		fmt.Fprint(writer, `{"message":"Resource not accessible by personal access token","documentation_url":"https://docs.github.com/rest"}`)
	}))
	defer server.Close()
	client := newTestClient(t, server)
	err := client.DeleteRunner(context.Background(), 42)
	if err == nil {
		t.Fatal("expected error")
	}
	if IsNotFound(err) {
		t.Fatal("403 must not be reported as 404")
	}
	text := err.Error()
	if !strings.Contains(text, "403") || !strings.Contains(text, "Resource not accessible") {
		t.Fatalf("error = %s", text)
	}
	if strings.Contains(text, "secret-token") {
		t.Fatal("token leaked into API error")
	}
}

func TestNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusNotFound)
		fmt.Fprint(writer, `{"message":"Not Found"}`)
	}))
	defer server.Close()
	client := newTestClient(t, server)
	err := client.DeleteRunner(context.Background(), 99)
	if err == nil || !IsNotFound(err) {
		t.Fatalf("error = %v", err)
	}
}

func TestNewValidation(t *testing.T) {
	tests := []Options{
		{},
		{BaseURL: "not-a-url", Organization: "example-org", Token: "x", APIVersion: "v"},
		{BaseURL: "https://api.github.com", Organization: "example-org", Token: "", APIVersion: "v"},
		{BaseURL: "https://api.github.com", Organization: "example-org", Token: "x", APIVersion: ""},
	}
	for _, options := range tests {
		if _, err := New(options); err == nil {
			t.Fatalf("expected error for %+v", options)
		}
	}
}

func TestEmptyRegistrationTokenRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"token":""}`)
	}))
	defer server.Close()
	client := newTestClient(t, server)
	if _, err := client.RegistrationToken(context.Background()); err == nil {
		t.Fatal("expected empty token error")
	}
}
