// Package github implements the small subset of the GitHub REST API used by
// ghrd. It does not require the gh command line tool.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	maxResponseBody = 8 << 20
	maxPages        = 1000
	defaultAgent    = "ghrd"
)

// Options configures a GitHub API client.
type Options struct {
	BaseURL      string
	Organization string
	Token        string
	APIVersion   string
	UserAgent    string
	HTTPClient   *http.Client
}

// Client talks to the GitHub Actions self-hosted runner API.
type Client struct {
	baseURL      string
	organization string
	token        string
	apiVersion   string
	userAgent    string
	httpClient   *http.Client
}

// RegistrationToken is a short-lived token used by config.sh.
type RegistrationToken struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

// Runner is a self-hosted runner returned by the API.
type Runner struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	OS     string  `json:"os"`
	Status string  `json:"status"`
	Busy   bool    `json:"busy"`
	Labels []Label `json:"labels"`
}

// Label is a runner label.
type Label struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// APIError is a structured GitHub API failure.
type APIError struct {
	Method           string
	Path             string
	StatusCode       int
	Message          string
	DocumentationURL string
}

func (e *APIError) Error() string {
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = http.StatusText(e.StatusCode)
	}
	if e.DocumentationURL != "" {
		return fmt.Sprintf("github api %s %s returned %d: %s (%s)", e.Method, e.Path, e.StatusCode, message, e.DocumentationURL)
	}
	return fmt.Sprintf("github api %s %s returned %d: %s", e.Method, e.Path, e.StatusCode, message)
}

// IsNotFound reports whether the API returned HTTP 404.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// New validates options and creates a client.
func New(options Options) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(options.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("github API base URL is empty")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("github API base URL is invalid")
	}
	if strings.TrimSpace(options.Organization) == "" {
		return nil, fmt.Errorf("github organization is empty")
	}
	if strings.TrimSpace(options.Token) == "" {
		return nil, fmt.Errorf("github token is empty")
	}
	if strings.TrimSpace(options.APIVersion) == "" {
		return nil, fmt.Errorf("github API version is empty")
	}
	agent := strings.TrimSpace(options.UserAgent)
	if agent == "" {
		agent = defaultAgent
	}
	client := options.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	return &Client{
		baseURL:      base,
		organization: strings.TrimSpace(options.Organization),
		token:        strings.TrimSpace(options.Token),
		apiVersion:   strings.TrimSpace(options.APIVersion),
		userAgent:    agent,
		httpClient:   client,
	}, nil
}

// RegistrationToken creates a new organization runner registration token.
func (c *Client) RegistrationToken(ctx context.Context) (RegistrationToken, error) {
	path := fmt.Sprintf("/orgs/%s/actions/runners/registration-token", url.PathEscape(c.organization))
	var token RegistrationToken
	if err := c.do(ctx, http.MethodPost, path, &token); err != nil {
		return RegistrationToken{}, err
	}
	if token.Token == "" {
		return RegistrationToken{}, fmt.Errorf("github API returned an empty registration token")
	}
	return token, nil
}

// ListRunners returns every self-hosted runner in the organization.
func (c *Client) ListRunners(ctx context.Context) ([]Runner, error) {
	var all []Runner
	for page := 1; page <= maxPages; page++ {
		path := fmt.Sprintf("/orgs/%s/actions/runners?per_page=100&page=%d", url.PathEscape(c.organization), page)
		var response struct {
			TotalCount int      `json:"total_count"`
			Runners    []Runner `json:"runners"`
		}
		if err := c.do(ctx, http.MethodGet, path, &response); err != nil {
			return nil, err
		}
		all = append(all, response.Runners...)
		if len(response.Runners) < 100 || len(all) >= response.TotalCount {
			return all, nil
		}
	}
	return nil, fmt.Errorf("github API pagination exceeded %d pages", maxPages)
}

// GetRunner fetches one runner by id.
func (c *Client) GetRunner(ctx context.Context, id int64) (Runner, error) {
	if id <= 0 {
		return Runner{}, fmt.Errorf("runner id must be positive")
	}
	path := fmt.Sprintf("/orgs/%s/actions/runners/%d", url.PathEscape(c.organization), id)
	var runner Runner
	if err := c.do(ctx, http.MethodGet, path, &runner); err != nil {
		return Runner{}, err
	}
	return runner, nil
}

// DeleteRunner removes a runner from the organization.
func (c *Client) DeleteRunner(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("runner id must be positive")
	}
	path := fmt.Sprintf("/orgs/%s/actions/runners/%d", url.PathEscape(c.organization), id)
	return c.do(ctx, http.MethodDelete, path, nil)
}

func (c *Client) do(ctx context.Context, method, path string, output any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("create github request: %w", err)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("X-GitHub-Api-Version", c.apiVersion)
	request.Header.Set("User-Agent", c.userAgent)

	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("github api %s %s: %w", method, path, err)
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBody+1))
	if err != nil {
		return fmt.Errorf("read github response: %w", err)
	}
	if len(raw) > maxResponseBody {
		return fmt.Errorf("github response exceeded %d bytes", maxResponseBody)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		apiErr := &APIError{
			Method:     method,
			Path:       path,
			StatusCode: response.StatusCode,
		}
		var payload struct {
			Message          string `json:"message"`
			DocumentationURL string `json:"documentation_url"`
		}
		if json.Unmarshal(raw, &payload) == nil {
			apiErr.Message = payload.Message
			apiErr.DocumentationURL = payload.DocumentationURL
		}
		return apiErr
	}
	if output == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, output); err != nil {
		return fmt.Errorf("decode github response: %w", err)
	}
	return nil
}
