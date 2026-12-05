package rediscache

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Invalidator broadcasts Redis cache writes to one local cache per process.
// Each node has its own consumer group, so every node receives each event.
type Invalidator[K comparable] struct {
	client *redis.Client
	stream string
	node   string
	decode func(string) (K, bool)
	delete func(K)
}

func NewInvalidator[K comparable](client *redis.Client, stream, node string, decode func(string) (K, bool), delete func(K)) (*Invalidator[K], error) {
	if client == nil || stream == "" || node == "" || decode == nil || delete == nil {
		return nil, errors.New("redis cache: invalidator requires client, stream, node, decoder and delete callback")
	}
	return &Invalidator[K]{client: client, stream: stream, node: node, decode: decode, delete: delete}, nil
}

// Publish adds a bounded batch of encoded keys to the invalidation stream.
func (i *Invalidator[K]) Publish(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	pipe := i.client.Pipeline()
	for _, key := range keys {
		pipe.XAdd(ctx, &redis.XAddArgs{Stream: i.stream, MaxLen: 100_000, Approx: true, Values: map[string]any{"key": key, "origin": i.node}})
	}
	_, err := pipe.Exec(ctx)
	return err
}

// Run consumes invalidations until ctx is canceled. The stable per-node group
// delivers pending events again after a process restart.
func (i *Invalidator[K]) Run(ctx context.Context) error {
	group := i.stream + ":" + i.node
	if err := i.client.XGroupCreateMkStream(ctx, i.stream, group, "$").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	for {
		pending, err := i.client.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: i.node, Streams: []string{i.stream, "0"}, Count: 256}).Result()
		if errors.Is(err, redis.Nil) || err == nil && len(pending) == 0 {
			break
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		i.handle(ctx, group, pending)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		streams, err := i.client.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: i.node, Streams: []string{i.stream, ">"}, Count: 256, Block: time.Second}).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) || ctx.Err() != nil {
				continue
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
			continue
		}
		i.handle(ctx, group, streams)
	}
}

func (i *Invalidator[K]) handle(ctx context.Context, group string, streams []redis.XStream) {
	for _, stream := range streams {
		for _, message := range stream.Messages {
			key, _ := message.Values["key"].(string)
			origin, _ := message.Values["origin"].(string)
			if key != "" && origin != i.node {
				if decoded, ok := i.decode(key); ok {
					i.delete(decoded)
				}
			}
			_ = i.client.XAck(ctx, i.stream, group, message.ID).Err()
		}
	}
}

// StringKey is a helper for cache keys whose stable string form is already
// unique within the stream namespace.
func StringKey(key string) (string, bool) { return key, key != "" }
