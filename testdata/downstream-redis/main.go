// Independent Redis consumer. Use only a disposable integration Redis server.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/redis/go-redis/v9"
)

func main() {
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		log.Fatal("requires a disposable Redis server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	cfg := stepharbor.Config{
		Storage:     redisqueue.Storage(redisqueue.Store{Client: client, Prefix: fmt.Sprintf("consumer-%d", time.Now().UnixNano())}),
		RecordCodec: record.RecordOptions{},
	}
	got, err := stepharbor.RunTask(ctx, cfg, "double", "1", "first", 21, func(_ context.Context, n int) (int, error) { return n * 2, nil })
	if err != nil || got != 42 {
		log.Fatalf("got %d, want 42, err %v", got, err)
	}
	fmt.Printf("Result: %d\n", got)
}
