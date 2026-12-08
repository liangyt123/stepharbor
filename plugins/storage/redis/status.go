package redis

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/redis/go-redis/v9"

	"github.com/liangyt123/stepharbor/src/queue"
)

var _ queue.JobInspector = Store{}

func (s Store) InspectJob(ctx context.Context, id string) (queue.JobStatus, error) {
	var zero queue.JobStatus
	if s.Client == nil || !validText(id, 128) {
		return zero, errors.New("queue redis: invalid job inspection")
	}
	// Read only the existing metadata hash; no Lua transition or payload read.
	raw, err := s.Client.HGet(ctx, s.root()+":jobs", id).Bytes()
	if errors.Is(err, redis.Nil) {
		return zero, queue.ErrJobNotFound
	}
	if err != nil {
		return zero, err
	}
	var r struct {
		record
		LastError string `json:"last_error"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return zero, err
	}
	j := r.job()
	return queue.JobStatus{ID: j.ID, Kind: j.Kind, Version: j.Version, State: queue.JobState(r.State), Attempt: j.Attempt, ReplayCount: j.ReplayCount, Generation: j.Generation, LastError: r.LastError, ReadyAt: j.ReadyAt, LeaseUntil: j.LeaseUntil, WaitKey: j.WaitKey, WaitUntil: j.WaitUntil}, nil
}
