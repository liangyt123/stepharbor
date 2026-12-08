//go:build !cgo

package main

import (
	"context"
	"strings"
	"testing"
)

func TestServeRequiresCGO(t *testing.T) {
	err := serveCommand(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "CGO") {
		t.Fatal(err)
	}
}
