package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	workflowplugin "github.com/liangyt123/stepharbor/plugins/workflow"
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
		configDirectory, configErr := os.UserConfigDir()
		if configErr != nil {
			configDirectory = ""
		}
		directory, directoryErr := resolveWorkflowStoreDirectory(
			os.Getenv("STEPHARBOR_WORKFLOW_DIR"), configDirectory, os.TempDir(),
		)
		if directoryErr != nil {
			err = directoryErr
		}
		var definitions *workflowplugin.FileStore
		if err == nil {
			definitions, err = workflowplugin.OpenFileStore(directory)
		}
		if err == nil {
			defer definitions.Close()
			server := newServer(client, definitions)
			switch os.Getenv("STEPHARBOR_MCP_TRANSPORT") {
			case "", "stdio":
				err = server.Run(ctx, &mcp.StdioTransport{MaxLineLength: wire.MaxRequest + 4096})
			case "http":
				err = serveHTTP(ctx, server, os.Getenv("STEPHARBOR_MCP_LISTEN"), os.Getenv("STEPHARBOR_MCP_TOKEN"), os.Getenv("STEPHARBOR_TOKEN"))
			default:
				err = fmt.Errorf("MCP transport must be stdio or http")
			}
		}
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}


func resolveWorkflowStoreDirectory(explicit, configDirectory, tempDirectory string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if configDirectory != "" {
		return filepath.Join(configDirectory, "stepharbor", "workflows"), nil
	}
	if tempDirectory != "" {
		return filepath.Join(tempDirectory, "stepharbor", "workflows"), nil
	}
	return "", errors.New("MCP workflow store requires STEPHARBOR_WORKFLOW_DIR or a writable config/temp directory")
}
