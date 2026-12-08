// Package redis provides a standalone Redis workflow store and Stream notifications.
package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/liangyt123/stepharbor/src/queue"
)

type Notifier struct {
	Client     redis.UniversalClient
	Prefix     string
	ConsumerID string
}

func (n Notifier) stream(version string) string {
	prefix := n.Prefix
	if prefix == "" {
		prefix = "workflow"
	}
	return fmt.Sprintf("%s:ready:%s", prefix, version)
}

func (n Notifier) consumerID() string {
	if n.ConsumerID != "" {
		return n.ConsumerID
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "worker"
	}
	return host
}

func (n Notifier) group(version string) string {
	return n.stream(version) + ":workers:" + n.consumerID()
}

func (n Notifier) Publish(ctx context.Context, message queue.OutboxMessage) error {
	if n.Client == nil || message.JobID == "" || message.Version == "" {
		return errors.New("queue redis: client, job ID, and version are required")
	}
	return n.Client.XAdd(ctx, &redis.XAddArgs{
		Stream: n.stream(message.Version), MaxLen: 100_000, Approx: true,
		Values: map[string]any{"job_id": message.JobID, "kind": message.Kind, "version": message.Version},
	}).Err()
}

// Wait consumes a stream entry only while the worker is idle. Each worker
// instance has a separate consumer group, so every instance receives a wakeup.
// Entries are hints: the worker still claims from the durable Store, and its
// polling interval recovers trimmed entries or an unavailable Redis service.
func (n Notifier) Wait(ctx context.Context, _ string, version string, timeout time.Duration) error {
	if n.Client == nil || version == "" || timeout <= 0 {
		return errors.New("queue redis: client, version, and positive wait are required")
	}
	stream, group, consumer := n.stream(version), n.group(version), n.consumerID()
	if err := n.Client.XGroupCreateMkStream(ctx, stream, group, "$").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	// Reclaim messages left pending for this stable consumer by a prior run.
	pending, err := n.Client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: group, Consumer: consumer, Streams: []string{stream, "0"}, Count: 1,
	}).Result()
	if err == nil && len(pending) > 0 {
		return n.ack(ctx, stream, group, pending)
	}
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	entries, err := n.Client.XReadGroup(waitCtx, &redis.XReadGroupArgs{
		Group: group, Consumer: consumer, Streams: []string{stream, ">"}, Count: 1, Block: timeout,
	}).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) || ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return n.ack(ctx, stream, group, entries)
}

func (n Notifier) ack(ctx context.Context, stream, group string, entries []redis.XStream) error {
	for _, batch := range entries {
		for _, entry := range batch.Messages {
			if err := n.Client.XAck(ctx, stream, group, entry.ID).Err(); err != nil {
				return err
			}
		}
	}
	return nil
}
