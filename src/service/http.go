package service

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func ValidToken(token string) bool {
	return len(token) >= 32 && len(token) <= 512 && !strings.ContainsAny(token, " \t\r\n")
}

// LoopbackAddress accepts only literal loopback IPs (not DNS names).
func LoopbackAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	return err == nil && port != "" && net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}

// Handler uses one local operator token. It is not a multi-tenant or
// Internet-facing authorization scheme.
func Handler(registry *Registry, token string) (http.Handler, error) {
	if registry == nil || !ValidToken(token) {
		return nil, errors.New("service: registry and 32-512 byte operator token required")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/call", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		write := func(code int, response Response) {
			raw, err := json.Marshal(response)
			if err != nil || len(raw) > MaxResponse {
				code = 500
				raw, _ = json.Marshal(Failure("response_limit", "response exceeds server limit"))
			}
			w.WriteHeader(code)
			_, _ = w.Write(raw)
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			write(401, Failure("unauthorized", "operator token required"))
			return
		}
		var req Request
		if err := Decode(http.MaxBytesReader(w, r.Body, MaxRequest), &req); err != nil {
			write(400, Failure("invalid_request", "malformed or oversized JSON request"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		write(200, registry.Call(ctx, req))
	})
	return mux, nil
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
	raw, err := json.Marshal(req)
	if err != nil || len(raw) > MaxRequest {
		return Response{}, errors.New("service: invalid or oversized request")
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return Response{}, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(r)
	if err != nil {
		return Response{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxResponse+1))
	if err != nil || len(body) > MaxResponse {
		return Response{}, errors.New("service: invalid or oversized response")
	}
	var out Response
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return out, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return Response{}, errors.New("service: trailing response data")
	}
	if res.StatusCode != 200 && out.Error == nil {
		return Response{}, errors.New("service: HTTP request failed")
	}
	return out, nil
}
