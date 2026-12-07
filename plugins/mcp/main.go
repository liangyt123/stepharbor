package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/liangyt123/stepharbor/src/service/wire"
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
		server := newServer(client)
		switch os.Getenv("STEPHARBOR_MCP_TRANSPORT") {
		case "", "stdio":
			err = server.Run(ctx, &mcp.StdioTransport{MaxLineLength: wire.MaxRequest + 4096})
		case "http":
			err = serveHTTP(ctx, server, os.Getenv("STEPHARBOR_MCP_LISTEN"), os.Getenv("STEPHARBOR_MCP_TOKEN"), os.Getenv("STEPHARBOR_TOKEN"))
		default:
			err = fmt.Errorf("MCP transport must be stdio or http")
		}
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
