// Package wire is the shared dependency-free JSON operator protocol and client.
package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const MaxRequest = 1 << 20
const MaxResponse = 8 << 20

type Node struct {
	ID        string          `json:"id"`
	Input     json.RawMessage `json:"input"`
	DependsOn []string        `json:"depends_on,omitempty"`
}

type Request struct {
	Operation  string          `json:"operation"`
	Capability string          `json:"capability,omitempty"`
	BindingID  string          `json:"binding_id,omitempty"`
	RunID      string          `json:"run_id,omitempty"`
	Input      json.RawMessage `json:"input,omitempty"`
	Nodes      []Node          `json:"nodes,omitempty"`
	Reason     string          `json:"reason,omitempty"`
}

type Descriptor struct {
	Name        string          `json:"name"`
	BindingID   string          `json:"binding_id,omitempty"`
	Description string          `json:"description"`
	Kind        string          `json:"kind"`
	InputSchema json.RawMessage `json:"input_schema"`
	MaxNodes    int             `json:"max_nodes,omitempty"`
	MaxParallel int             `json:"max_parallel,omitempty"`
	Operations  []string        `json:"operations"`
}

type Fault struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Response struct {
	Data  any    `json:"data,omitempty"`
	Error *Fault `json:"error,omitempty"`
}

func Failure(code, message string) Response {
	return Response{Error: &Fault{Code: code, Message: message}}
}

// Keep the wire protocol standard-library-only. Framing is shared by
// requests and typed responses without importing runtime packages.
func decodeOne(d *json.Decoder, dst any) (error, bool) {
	if err := d.Decode(dst); err != nil {
		return err, false
	}
	return nil, d.Decode(new(any)) == io.EOF
}

func Decode(r io.Reader, dst any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	first, complete := decodeOne(d, dst)
	if first != nil {
		return first
	}
	if !complete {
		return errors.New("service: trailing JSON")
	}
	return nil
}

func ValidToken(token string) bool {
	return len(token) >= 32 && len(token) <= 512 && !strings.ContainsAny(token, " \t\r\n")
}

// LoopbackAddress accepts only literal loopback IPs (not DNS names).
func LoopbackAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	return err == nil && port != "" && net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}

type Client struct {
	endpoint string
	token    string
	http     *http.Client
}

func NewClient(endpoint, token string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || !LoopbackAddress(u.Host) || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || !ValidToken(token) {
		return nil, errors.New("service: loopback HTTP endpoint and operator token required")
	}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext}
	return &Client{endpoint: strings.TrimSuffix(endpoint, "/") + "/v1/call", token: token, http: &http.Client{
		Transport: transport,
		Timeout:   25 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func (c *Client) Call(ctx context.Context, req Request) (Response, error) {
	data, fault, err := Call[any](ctx, c, req)
	return Response{Data: data, Error: fault}, err
}

// Call decodes the response directly into T using the same bounded transport.
// The method Client.Call retains the legacy any-valued response contract.
func Call[T any](ctx context.Context, c *Client, req Request) (T, *Fault, error) {
	var out struct {
		Data  T      `json:"data,omitempty"`
		Error *Fault `json:"error,omitempty"`
	}
	raw, err := json.Marshal(req)
	if err != nil || len(raw) > MaxRequest {
		return out.Data, nil, errors.New("service: invalid or oversized request")
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return out.Data, nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(r)
	if err != nil {
		return out.Data, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxResponse+1))
	if err != nil || len(body) > MaxResponse {
		return out.Data, nil, errors.New("service: invalid or oversized response")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	first, complete := decodeOne(decoder, &out)
	if first != nil {
		return out.Data, out.Error, first
	}
	if !complete {
		return out.Data, nil, errors.New("service: trailing response data")
	}
	if res.StatusCode != 200 && out.Error == nil {
		return out.Data, nil, errors.New("service: HTTP request failed")
	}
	return out.Data, out.Error, nil
}
