// This consumer imports the native memory backend, not the combined presets.
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/storage/memory"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: memory.Storage(), RecordCodec: record.RecordOptions{}}
	for _, input := range []int{21, 22} {
		// RunTask opens a fresh application. Reusing the logical job ID must
		// not carry a previous application's result into this memory domain.
		got, err := stepharbor.RunTask(ctx, cfg, "double", "1", "same-job", input, func(_ context.Context, n int) (int, error) { return n * 2, nil })
		if err != nil || got != input*2 {
			log.Fatalf("got %d, want %d, err %v", got, input*2, err)
		}
		fmt.Printf("Result: %d\n", got)
	}
}
