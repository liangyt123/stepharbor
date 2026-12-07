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
	dir := os.Getenv("SCIENCE_DIR")
	if dir == "" {
		dir = "investigation-data"
	}
	handler, closeService, err := openService(ctx, dir)
	if err != nil {
		log.Fatal(err)
	}
	defer closeService()
	log.Print("listening on http://127.0.0.1:8099")
	if err := httpkit.Serve(ctx, "127.0.0.1:8099", handler); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
