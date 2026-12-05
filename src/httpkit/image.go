// Package httpkit provides HTTP clients, servers, and request handlers for workflows.
package httpkit

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	"io"
	"net/http"
	"net/url"
	"strings"
)

var (
	ErrImageRejected    = errors.New("httpkit: image rejected")
	ErrImageUnavailable = errors.New("httpkit: image service unavailable")
)

// ImageAllowlist limits remote image retrieval to explicitly configured HTTP
// origins, with response-size and decoded-dimension limits.
type ImageAllowlist struct{ origins map[string]struct{} }

func NewImageAllowlist(values ...string) *ImageAllowlist {
	allow := &ImageAllowlist{origins: make(map[string]struct{}, len(values))}
	for _, raw := range values {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") &&
			(u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" {
			allow.origins[u.Scheme+"://"+strings.ToLower(u.Host)] = struct{}{}
		}
	}
	return allow
}

func (a *ImageAllowlist) Allows(raw string) bool {
	if a == nil || len(raw) > 4096 || strings.ContainsAny(raw, "#\\ \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	_, ok := a.origins[u.Scheme+"://"+strings.ToLower(u.Host)]
	return ok
}

func (a *ImageAllowlist) Fetch(ctx context.Context, client *http.Client, raw string) (image.Image, error) {
	if !a.Allows(raw) {
		return nil, ErrImageRejected
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, ErrImageRejected
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrImageUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		return nil, ErrImageUnavailable
	}
	const maxBytes = 5 << 20
	if res.StatusCode != http.StatusOK || res.ContentLength > maxBytes {
		return nil, ErrImageRejected
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, ErrImageUnavailable
	}
	if len(data) > maxBytes {
		return nil, ErrImageRejected
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4_000_000/cfg.Height {
		return nil, ErrImageRejected
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrImageRejected
	}
	return img, nil
}
