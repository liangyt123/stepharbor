// stepharbor provides development commands and the local operator client.
// The SQLite demonstration service is available in CGO-enabled builds.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/liangyt123/stepharbor/src/service/wire"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	args := os.Args[1:]
	machine := len(args) > 0 && args[0] == "--json-errors"
	if machine {
		args = args[1:]
	}
	if len(args) == 2 && args[0] == "init" && args[1] == "--json" {
		machine = true
	}
	if !machine {
		notifyUpdate(ctx, args)
	}
	if err := run(ctx, args); err != nil {
		_ = emitCLIError(os.Stderr, err, machine)
		os.Exit(1)
	}
}

const usage = `Usage: stepharbor [--json-errors] <command>
  init       Install development guidance from the project's pinned module [--json]
  doctor     Check the selected development environment
  env        Inspect, check, export or prepare the project environment
  audit      Run the architecture audit at the project's pinned version
  search     Search the pinned core and plugin capability indexes
  harvest    Scan local audit evidence or initialize a capability proposal
  contribute Manage and explicitly submit a reviewed proposal
  check      Check Go formatting, vet and tests (or staged formatting)
  hooks      Install, inspect or remove the consumer pre-commit hook
  ci         Initialize a pinned consumer workflow or run local checks
  sync       Preview or apply version-matched Skill synchronization
  outdated   Check stable release availability without changing the project
  update     Check releases or preview a version change
  version    Show CLI build version
  serve      Start the local SQLite demonstration service (CGO build)
  call       Call a registered local capability
  help       Show help for a command (e.g. help contribute)`

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	if message, ok := commandHelp(args); ok {
		fmt.Println(message)
		return nil
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Println(usage)
		return nil
	case "sync":
		return syncCommand(ctx, args[1:])
	case "outdated", "update":
		return updateCommand(ctx, args)
	case "check", "hooks", "ci":
		if err := quality(ctx, args); err != nil {
			return err
		}
		if args[0] == "check" && len(args) == 2 && args[1] == "--staged" {
			remindContributions(ctx, os.Stderr)
		}
		return nil
	case "search":
		return discovery(ctx, args)
	case "harvest", "contribute":
		return contribution(ctx, args)
	case "env", "doctor":
		return environment(ctx, args)
	case "version", "init", "audit":
		return development(ctx, args)
	case "serve":
		return serveCommand(ctx, args[1:])
	case "call":
		if len(args) > 2 {
			return errors.New("call accepts a JSON file or stdin (-)")
		}
		var reader io.Reader = os.Stdin
		if len(args) == 2 && args[1] != "-" {
			f, err := os.Open(args[1])
			if err != nil {
				return err
			}
			defer f.Close()
			reader = f
		}
		raw, err := io.ReadAll(io.LimitReader(reader, wire.MaxRequest+1))
		if err != nil || len(raw) > wire.MaxRequest {
			return errors.New("call: request too large")
		}
		var req wire.Request
		if err := wire.Decode(bytes.NewReader(raw), &req); err != nil {
			return err
		}
		endpoint := os.Getenv("STEPHARBOR_URL")
		if endpoint == "" {
			endpoint = "http://127.0.0.1:8787"
		}
		client, err := wire.NewClient(endpoint, os.Getenv("STEPHARBOR_TOKEN"))
		if err != nil {
			return err
		}
		response, err := client.Call(ctx, req)
		if err != nil {
			return err
		}
		if err := json.NewEncoder(os.Stdout).Encode(response); err != nil {
			return err
		}
		if response.Error != nil {
			return errors.New(response.Error.Code)
		}
		return nil
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}
