package httpkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

var ErrResponseTooLarge = errors.New("httpkit: response exceeds configured limit")

// StatusError gives workflow retry policies the status and Retry-After hint.
type StatusError struct {
	Status  int
	RetryAt time.Time
}

func (e *StatusError) Error() string { return fmt.Sprintf("httpkit: HTTP %d", e.Status) }

func (e *StatusError) Permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusTooManyRequests
}

// JSONConfig binds a reusable JSON client to Engine-owned network resources.
type JSONConfig struct {
	BaseURL          string
	Client           *http.Client
	Resources        *scheduler.Resources
	MaxResponseBytes int64
	Timeout          time.Duration
}

type JSONClient struct{ config JSONConfig }

// JSONOperation turns a fixed JSON endpoint into a lifecycle-managed typed
// Operation, ready to register with Engine and reference from a Workflow step.
// Configure may customize execution policy, but not the endpoint handler or batching.
// Resource policies must not reacquire the network permit owned by CallJSON.
func JSONOperation[Q, R any](client *JSONClient, name, path string, timeout time.Duration, observe func(operation.Observation), configure ...func(*operation.Config[Q, R])) (*operation.Operation[Q, R], error) {
	if client == nil || name == "" || path == "" {
		return nil, errors.New("httpkit: client, operation name, and endpoint path are required")
	}
	cfg := operation.Config[Q, R]{Name: name, Timeout: timeout, Observe: observe}
	for _, apply := range configure {
		if apply == nil {
			return nil, errors.New("httpkit: nil operation configuration")
		}
		apply(&cfg)
	}
	if cfg.Name != name || cfg.Handle != nil || cfg.Batch != nil || cfg.HandleMany != nil {
		return nil, errors.New("httpkit: JSON operation owns its name and single-request handler")
	}
	cfg.Handle = func(ctx context.Context, input Q) (R, error) {
		var output R
		err := client.CallJSON(ctx, path, input, &output)
		return output, err
	}
	return operation.New(cfg)
}

func NewJSONClient(config JSONConfig) (*JSONClient, error) {
	parsed, err := url.ParseRequestURI(config.BaseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("httpkit: absolute base URL is required")
	}
	if config.MaxResponseBytes == 0 {
		config.MaxResponseBytes = 64 << 10
	}
	if config.MaxResponseBytes < 1 || config.MaxResponseBytes > 64<<20 {
		return nil, errors.New("httpkit: response limit must be between 1 byte and 64 MiB")
	}
	if config.Timeout < 0 {
		return nil, errors.New("httpkit: timeout must not be negative")
	}
	if config.Client == nil {
		timeout := config.Timeout
		if timeout == 0 {
			timeout = 2 * time.Second
		}
		if timeout <= 0 {
			return nil, errors.New("httpkit: timeout must be positive")
		}
		limit := 1
		if config.Resources != nil {
			limit = config.Resources.NetworkSlots()
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConns = limit
		transport.MaxIdleConnsPerHost = limit
		transport.MaxConnsPerHost = limit
		config.Client = &http.Client{Timeout: timeout, Transport: transport}
	}
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	return &JSONClient{config: config}, nil
}

func (c *JSONClient) Close() { c.config.Client.CloseIdleConnections() }

// CallJSON sends one bounded JSON POST. Resource permits cover network I/O;
// JSON encoding and decoding run outside the permit.
func (c *JSONClient) CallJSON(ctx context.Context, path string, input, output any) error {
	return c.CallJSONMethod(ctx, http.MethodPost, path, nil, input, output)
}

// CallJSONMethod reuses the bounded transport for fixed REST operations.
// Query parameters are encoded separately from the endpoint path.
func (c *JSONClient) CallJSONMethod(ctx context.Context, method, path string, query url.Values, input, output any) error {
	if c == nil || c.config.Client == nil {
		return errors.New("httpkit: client is required")
	}
	if c.config.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.config.Timeout)
		defer cancel()
	}
	endpoint, err := url.JoinPath(c.config.BaseURL, path)
	if err != nil {
		return err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return err
	}
	if query != nil {
		u.RawQuery = query.Encode()
	}
	var body io.Reader
	if method != http.MethodGet || input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	var responseBody []byte
	request := func() error {
		response, err := c.config.Client.Do(req)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return statusError(response)
		}
		responseBody, err = io.ReadAll(io.LimitReader(response.Body, c.config.MaxResponseBytes+1))
		if err != nil {
			return err
		}
		if int64(len(responseBody)) > c.config.MaxResponseBytes {
			return ErrResponseTooLarge
		}
		return nil
	}
	var resourcesErr error
	if scope := scheduler.ScopeFrom(ctx); scope != nil {
		resourcesErr = scope.Network(ctx, request)
	} else if c.config.Resources != nil {
		resourcesErr = c.config.Resources.Network(ctx, request)
	} else {
		resourcesErr = request()
	}
	if resourcesErr != nil || output == nil {
		return resourcesErr
	}
	return json.Unmarshal(responseBody, output)
}

func statusError(response *http.Response) error {
	err := &StatusError{Status: response.StatusCode}
	if response.StatusCode != http.StatusTooManyRequests && response.StatusCode != http.StatusServiceUnavailable {
		return err
	}
	raw := strings.TrimSpace(response.Header.Get("Retry-After"))
	if seconds, parseErr := strconv.ParseUint(raw, 10, 32); parseErr == nil {
		err.RetryAt = time.Now().Add(time.Duration(seconds) * time.Second)
	} else if date, dateErr := http.ParseTime(raw); dateErr == nil {
		err.RetryAt = date
	}
	return err
}
