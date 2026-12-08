// Serve a revision-bound automated test platform.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/liangyt123/stepharbor/src/httpkit"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir := os.Getenv("AUTOTEST_DIR")
	if dir == "" {
		dir = "autotest-data"
	}
	service, err := openTesting(ctx, dir)
	if err != nil {
		log.Fatal(err)
	}
	defer service.Close()
	log.Print("automated testing listening on http://127.0.0.1:8095")
	if err := httpkit.Serve(ctx, "127.0.0.1:8095", service.routes()); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
