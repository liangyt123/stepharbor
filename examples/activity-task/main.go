// Serve activity progress and durable points awards.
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
	path := os.Getenv("ACTIVITY_DB")
	if path == "" {
		path = "activity.db"
	}
	service, err := openActivity(ctx, path)
	if err != nil {
		log.Fatal(err)
	}
	defer service.Close()
	log.Print("activity service listening on http://127.0.0.1:8093")
	if err := httpkit.Serve(ctx, "127.0.0.1:8093", service.routes()); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
