package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestCompletedRetention(t *testing.T) {
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	store := Store{Client: client, Prefix: fmt.Sprintf("retention-%d", time.Now().UnixNano())}
	defer func() {
		iter := client.Scan(context.Background(), 0, store.root()+":*", 0).Iterator()
		for iter.Next(context.Background()) {
			_ = client.Del(context.Background(), iter.Val()).Err()
		}
	}()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"done1", "done2", "failed", "active"} {
		must(store.Transact(ctx, func(tx queue.Transaction) error {
			if err := store.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "demo", Version: "1", Subject: "test", Payload: []byte("state"), ReadyAt: time.Now()}); err != nil {
				return err
			}
			return store.EmitEvent(ctx, tx, id, "callback", []byte{0, 255})
		}))
	}
	jobs, err := store.Claim(ctx, "demo", "1", 4, time.Minute)
	must(err)
	if len(jobs) != 4 {
		t.Fatalf("claimed %d", len(jobs))
	}
	for _, job := range jobs {
		switch job.ID {
		case "done1", "done2":
			must(store.Apply(ctx, job, queue.Transition{Complete: true, Result: []byte(`"result"`)}))
		case "failed":
			must(store.Fail(ctx, job, errors.New("failure")))
		}
	}
	n, err := store.PurgeCompleted(ctx, time.Now().Add(-time.Hour), 10)
	must(err)
	if n != 0 {
		t.Fatal("purged recent result")
	}
	for i := 0; i < 2; i++ {
		n, err = store.PurgeCompleted(ctx, time.Now().Add(time.Second), 1)
		must(err)
		if n != 1 {
			t.Fatalf("expected bounded deletion, got %d", n)
		}
	}
	for _, id := range []string{"done1", "done2"} {
		var result string
		if err := store.LoadResult(ctx, id, &result, recordcodec.UnmarshalRecord); !errors.Is(err, ErrResultMissing) {
			t.Fatal(err)
		}
		if client.HExists(ctx, store.root()+":jobs", id).Val() || client.Exists(ctx, store.root()+":events:"+id).Val() != 0 {
			t.Fatal("retained completed metadata or events")
		}
	}
	for _, id := range []string{"failed", "active"} {
		if !client.HExists(ctx, store.root()+":jobs", id).Val() || !client.HExists(ctx, store.root()+":payloads", id).Val() {
			t.Fatal("purged non-completed job")
		}
		event, err := store.Event(ctx, id, "callback", time.Now().Add(time.Minute))
		must(err)
		if string(event) != string([]byte{0, 255}) {
			t.Fatal("lost callback")
		}
	}
}
