//go:build !cgo

package main

import (
	"context"
	"errors"
)

func serveCommand(context.Context, []string) error {
	return errors.New("serve requires a CGO-enabled build with the SQLite driver; development commands and call are available without CGO")
}
