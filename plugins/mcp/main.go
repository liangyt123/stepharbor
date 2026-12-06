package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"stepharbor/src/service/wire"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	endpoint := os.Getenv("STEPHARBOR_URL")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8787"
	}
	client, err := wire.NewClient(endpoint, os.Getenv("STEPHARBOR_TOKEN"))
	if err == nil {
		err = newServer(client).Run(ctx, &mcp.StdioTransport{MaxLineLength: wire.MaxRequest + 4096})
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
