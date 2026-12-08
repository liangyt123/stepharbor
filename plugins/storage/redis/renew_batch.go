package redis

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

var _ queue.BatchRenewer = Store{}

// RenewBatch pipelines independently fenced script commands. Only a definite
// NOSCRIPT response is retried; transport errors are never replayed blindly.
func (s Store) RenewBatch(ctx context.Context, jobs []queue.Job, lease time.Duration) []error {
	out := make([]error, len(jobs))
	if s.Client == nil || lease < time.Millisecond || lease > 24*time.Hour {
		for i := range out {
			out[i] = errors.New("queue redis: invalid batch renewal")
		}
		return out
	}
	keys := []string{s.root()}
	for start := 0; start < len(jobs); start += 64 {
		end := min(start+64, len(jobs))
		pipe := s.Client.Pipeline()
		cmds := make([]*redis.Cmd, end-start)
		reqs := make([]request, end-start)
		count := 0
		for i := start; i < end; i++ {
			job := jobs[i]
			if !validText(job.ID, 128) || job.Fence == 0 {
				out[i] = errors.New("queue redis: invalid leased job")
				continue
			}
			req := request{ID: job.ID, Fence: job.Fence, Lease: lease.Milliseconds()}
			body, err := json.Marshal(req)
			if err != nil {
				out[i] = err
				continue
			}
			reqs[i-start] = req
			cmds[i-start] = pipe.EvalSha(ctx, storeScript.Hash(), keys, "renew", body)
			count++
		}
		if count == 0 {
			continue
		}
		_, execErr := pipe.Exec(ctx)
		for i, cmd := range cmds {
			if cmd == nil {
				continue
			}
			err := cmd.Err()
			if err != nil && strings.HasPrefix(strings.TrimPrefix(err.Error(), "ERR "), "NOSCRIPT") {
				_, out[start+i] = s.run(ctx, "renew", reqs[i])
				continue
			}
			if err == nil && cmd.Val() == nil && execErr != nil {
				err = execErr
			}
			out[start+i] = storeError("renew", err)
		}
	}
	return out
}
