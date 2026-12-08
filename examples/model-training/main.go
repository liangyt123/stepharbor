// Serve synthetic model training with bounded resource admission.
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
	dir := os.Getenv("TRAINING_DIR")
	if dir == "" {
		dir = "training-data"
	}
	service, err := openTraining(ctx, dir)
	if err != nil {
		log.Fatal(err)
	}
	defer service.Close()
	log.Print("training service listening on http://127.0.0.1:8096")
	if err := httpkit.Serve(ctx, "127.0.0.1:8096", service.routes()); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
