package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

// client is a cookie-session API client.
type client struct {
	base string
	http *http.Client
}

func newClient(base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{base: strings.TrimRight(base, "/"), http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

type statusError struct {
	method, path string
	code         int
	body         string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.method, e.path, e.code, truncate(e.body, 400))
}

func hasStatus(err error, codes ...int) bool {
	var status *statusError
	if !errors.As(err, &status) {
		return false
	}
	for _, code := range codes {
		if status.code == code {
			return true
		}
	}
	return false
}

// raw sends a request and returns the body of a 2xx answer.
func (c *client) raw(ctx context.Context, method, path string, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, &statusError{method, path, resp.StatusCode, string(answer)}
	}
	return answer, nil
}

func (c *client) get(ctx context.Context, path string) (any, error) {
	answer, err := c.raw(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(answer, &out); err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	return out, nil
}

// create POSTs body and returns the answer's id.
func (c *client) create(ctx context.Context, path string, body any) (string, error) {
	answer, err := c.raw(ctx, http.MethodPost, path, body)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
		// An issued SLA report carries its id in the issue block.
		Issued struct {
			ID string `json:"id"`
		} `json:"issued"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		return "", fmt.Errorf("POST %s: %w", path, err)
	}
	if out.ID == "" {
		out.ID = out.Issued.ID
	}
	if out.ID == "" {
		return "", fmt.Errorf("POST %s: no id in response: %s", path, truncate(string(answer), 200))
	}
	return out.ID, nil
}

func (c *client) login(ctx context.Context, user, password string) error {
	_, err := c.raw(ctx, http.MethodPost, "/api/v1/auth/login", map[string]string{"username": user, "password": password})
	return err
}

// inWorkspace adds the tenant scope to an API path.
func inWorkspace(path, workspace string) string {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "tenant_id=" + url.QueryEscape(workspace)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
