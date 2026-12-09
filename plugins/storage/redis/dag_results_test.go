package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestDAGParentResultBatches(t *testing.T) {
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	base := Store{Client: client, Prefix: fmt.Sprintf("dag-result-batch-%d", time.Now().UnixNano())}
	store, err := NewGraphStore(base)
	if err != nil {
		t.Fatal(err)
	}
	key := base.root() + ":results"
	t.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })

	ids := make([]string, 19)
	fields := make(map[string]any, len(ids))
	for i := range ids {
		ids[i] = model.JobID("graph", fmt.Sprintf("parent-%02d", len(ids)-i))
		fields[ids[i]] = strconv.Itoa(i)
	}
	if err := client.HSet(ctx, key, fields).Err(); err != nil {
		t.Fatal(err)
	}
	seen := 0
	err = store.LoadParentResults(ctx, ids, func(i int, raw []byte) error {
		if i != seen || string(raw) != strconv.Itoa(i) {
			t.Fatalf("parent index=%d value=%q, want index and value %d", i, raw, seen)
		}
		seen++
		return nil
	})
	if err != nil || seen != len(ids) {
		t.Fatalf("decoded %d results: %v", seen, err)
	}
	if err := client.HDel(ctx, key, ids[len(ids)-1]).Err(); err != nil {
		t.Fatal(err)
	}
	err = store.LoadParentResults(ctx, ids, func(int, []byte) error { return nil })
	if !errors.Is(err, queue.ErrResultPending) || !errors.Is(err, ErrResultMissing) {
		t.Fatalf("missing parent result: %v", err)
	}
}
