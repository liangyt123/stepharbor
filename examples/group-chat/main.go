// Serve a durable group-chat application; business work starts with requests.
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
	path := os.Getenv("CHAT_DB")
	if path == "" {
		path = "chat.db"
	}
	service, err := openChat(ctx, path, maxMembers)
	if err != nil {
		log.Fatal(err)
	}
	defer service.Close()
	log.Print("group chat listening on http://127.0.0.1:8092")
	if err := httpkit.Serve(ctx, "127.0.0.1:8092", service.routes()); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
