// Serve a local payment application backed by a simulated payment channel.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/liangyt123/stepharbor/src/httpkit"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir := os.Getenv("PAYMENT_DIR")
	if dir == "" {
		dir = "payment-data"
	}
	service, err := openPayment(ctx, dir, 2*time.Minute)
	if err != nil {
		log.Fatal(err)
	}
	defer service.Close()
	log.Print("payment service listening on http://127.0.0.1:8094")
	if err := httpkit.Serve(ctx, "127.0.0.1:8094", service.routes()); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
