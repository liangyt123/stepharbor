package cache_test

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/liangyt123/stepharbor/plugins/cache"
)

// Use the same reader constructor for a live resource. The example uses an
// in-memory stream so it needs no external service or filesystem.
func ExampleBindReader_managed() {
	ctx := context.Background()
	reader := cache.BindReader(cache.ReadPolicy[struct{}, io.ReadCloser]{
		Load: func(context.Context, struct{}) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("ready")), nil
		},
		Release: func(r io.ReadCloser) { _ = r.Close() },
	})
	defer reader.Close()

	key := struct{}{}
	if err := reader.Load(ctx, key); err != nil {
		panic(err)
	}
	hit, err := reader.Use(ctx, key, func(r io.ReadCloser) error {
		data, err := io.ReadAll(r)
		if err == nil {
			fmt.Println(string(data))
		}
		return err
	})
	if err != nil || !hit {
		panic("resource unavailable")
	}
	if err := reader.Delete(ctx, key); err != nil {
		panic(err)
	}
	// Output:
	// ready
}
