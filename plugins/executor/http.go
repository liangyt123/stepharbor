package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type HTTP struct {
	base        string
	token       string
	client      *http.Client
	maxResponse int64
}

var _ Executor = (*HTTP)(nil)

// NewHTTP configures a trusted remote service. Production endpoints should
// use HTTPS; plaintext HTTP is accepted only for loopback development.
// Requests are bounded by both context and client timeout. Redirects are
// not followed, so authorization cannot be forwarded to another endpoint.
func NewHTTP(endpoint, token string, timeout time.Duration, maxResponse int64) (*HTTP, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || timeout <= 0 || maxResponse < 1 || maxResponse > 16<<20 {
		return nil, ErrInvalid
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")) {
		return nil, ErrInvalid
	}
	return &HTTP{base: strings.TrimRight(u.String(), "/"), token: token, client: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, maxResponse: maxResponse}, nil
}
func (s *HTTP) Submit(ctx context.Context, spec Spec) (Status, error) {
	if err := spec.Validate(); err != nil {
		return Status{}, err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return Status{}, err
	}
	return s.call(ctx, http.MethodPut, spec.ID, bytes.NewReader(raw))
}
func (s *HTTP) Inspect(ctx context.Context, id string) (Status, error) {
	return s.call(ctx, http.MethodGet, id, nil)
}
func (s *HTTP) Cancel(ctx context.Context, id string) (Status, error) {
	return s.call(ctx, http.MethodDelete, id, nil)
}
func (s *HTTP) call(ctx context.Context, method, id string, body io.Reader) (Status, error) {
	if !ValidID(id) {
		return Status{}, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+"/executions/"+id, body)
	if err != nil {
		return Status{}, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return Status{}, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		return Status{}, ErrMissing
	case http.StatusConflict:
		return Status{}, ErrConflict
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return Status{}, fmt.Errorf("executor: HTTP status %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, s.maxResponse+1))
	if err != nil {
		return Status{}, err
	}
	if int64(len(raw)) > s.maxResponse {
		return Status{}, ErrInvalid
	}
	var status Status
	if err := json.Unmarshal(raw, &status); err != nil {
		return Status{}, err
	}
	if err := status.Validate(id); err != nil {
		return Status{}, err
	}
	return status, nil
}
