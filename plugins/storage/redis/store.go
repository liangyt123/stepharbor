package redis

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"

	"github.com/liangyt123/stepharbor/src/queue"
)

var (
	ErrInvalidKeyType    = errors.New("queue redis: unexpected key type")
	ErrJobExists         = errors.New("queue redis: job already exists")
	ErrJobMissing        = errors.New("queue redis: job does not exist")
	ErrResultMissing     = errors.New("queue redis: result does not exist")
	ErrEventConflict     = errors.New("queue redis: callback payload conflicts with the stored event")
	ErrEventClosed       = errors.New("queue redis: job no longer accepts callbacks")
	ErrEventLate         = errors.New("queue redis: callback deadline passed")
	ErrUnsupportedEffect = errors.New("queue redis: transactional application effects are unsupported")
)

//go:embed store.lua
var storeLua string

var storeScript = redis.NewScript(storeLua)

// Store persists workflow state and its callback inbox on a standalone Redis
// server. Use a distinct Prefix for each independent queue and configure Redis
// disk persistence and noeviction. Transact stages Enqueue and EmitEvent calls;
// application database writes and Transition.Effect are outside this adapter.
type Store struct {
	Client *redis.Client
	Prefix string
	Wakeup *queue.Wakeup // optional in-process commit hints
}

var (
	_ queue.Store          = Store{}
	_ queue.DeadlineEvents = Store{}
	_ queue.Events         = Store{}
	_ queue.ResultReader   = Store{}
	_ queue.RecoveryStore  = Store{}
)

type record struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Version     string `json:"version"`
	Subject     string `json:"subject"`
	TraceParent string `json:"trace_parent,omitempty"`
	TraceState  string `json:"trace_state,omitempty"`
	Payload     []byte `json:"-"`
	State       string `json:"state"`
	ReadyAt     int64  `json:"ready_at"`
	LeaseUntil  int64  `json:"lease_until,omitempty"`
	WaitUntil   int64  `json:"wait_until,omitempty"`
	WaitKey     string `json:"wait_key,omitempty"`
	Attempt     int    `json:"attempt"`
	ReplayCount int    `json:"replay_count"`
	Generation  uint64 `json:"generation"`
	Fence       uint64 `json:"fence"`
}

func (r record) job() queue.Job {
	job := queue.Job{
		ID: r.ID, Kind: r.Kind, Version: r.Version, Subject: r.Subject,
		TraceParent: r.TraceParent, TraceState: r.TraceState, Payload: r.Payload,
		Attempt: r.Attempt, ReplayCount: r.ReplayCount, Generation: r.Generation, Fence: r.Fence,
		ReadyAt: time.UnixMilli(r.ReadyAt).UTC(), WaitKey: r.WaitKey,
	}
	if r.LeaseUntil != 0 {
		job.LeaseUntil = time.UnixMilli(r.LeaseUntil).UTC()
	}
	if r.WaitKey != "" {
		job.WaitUntil = time.UnixMilli(r.WaitUntil).UTC()
	}
	return job
}

type request struct {
	GroupID       string           `json:"group_id,omitempty"`
	Cursor        int              `json:"cursor,omitempty"`
	Policy        queue.JoinPolicy `json:"policy,omitempty"`
	Quorum        int              `json:"quorum,omitempty"`
	Children      []record         `json:"children,omitempty"`
	ChildPayloads [][]byte         `json:"-"`
	BatchJob      *record          `json:"batch_job,omitempty"`

	ClaimID     string  `json:"claim_id,omitempty"`
	ID          string  `json:"id,omitempty"`
	Job         *record `json:"job,omitempty"`
	Kind        string  `json:"kind,omitempty"`
	Version     string  `json:"version,omitempty"`
	Limit       int     `json:"limit,omitempty"`
	After       string  `json:"after"`
	Fence       uint64  `json:"fence,omitempty"`
	Lease       int64   `json:"lease,omitempty"`
	Next        string  `json:"next,omitempty"`
	Key         string  `json:"key,omitempty"`
	Deadline    int64   `json:"deadline"`
	ReadyAt     int64   `json:"ready_at"`
	Payload     []byte  `json:"-"`
	KeepPayload bool    `json:"keep_payload,omitempty"`
	Result      []byte  `json:"-"`
	Cause       string  `json:"cause,omitempty"`
}

type storeTx struct {
	store   Store
	updates []request
	closed  bool
}

func (s Store) root() string {
	return "stepharbor:store:v3:" + base64.RawURLEncoding.EncodeToString([]byte(s.Prefix))
}

func (s Store) run(ctx context.Context, op string, arg any) (any, error) {
	if s.Client == nil {
		return nil, errors.New("queue redis: client is required")
	}
	body, err := json.Marshal(arg)
	if err != nil {
		return nil, err
	}
	args := []any{op, body}
	// Binary arguments bypass JSON and base64. Transaction items each have
	// one payload argument; an apply carries the checkpoint and result.
	switch value := arg.(type) {
	case leasedRunRequest:
		for _, change := range value.Changes {
			args = append(args, change.result)
		}
	case graphRequest:
		for _, payload := range value.payloads {
			args = append(args, payload)
		}
	case []request:
		for _, item := range value {
			args = append(args, item.Payload)
		}
	case request:
		if op == "apply" || op == "spawn" || op == "child_apply" || op == "dag_apply" {
			args = append(args, value.Payload, value.Result)
			for _, payload := range value.ChildPayloads {
				args = append(args, payload)
			}
		}
	}
	result, err := storeScript.Run(ctx, s.Client, []string{s.root()}, args...).Result()
	if err == nil {
		return result, nil
	}
	return nil, storeError(op, err)
}

func storeError(op string, err error) error {
	if err == nil {
		return nil
	}
	switch strings.TrimPrefix(err.Error(), "ERR ") {
	case "SH_LEASE_LOST":
		return queue.ErrLeaseLost
	case "SH_EVENT_PENDING":
		return queue.ErrEventPending
	case "SH_JOIN_BUSY":
		return ErrJoinBusy
	case "SH_EVENT_EXPIRED":
		return queue.ErrEventExpired
	case "SH_INVALID_KEY_TYPE":
		return ErrInvalidKeyType
	case "SH_EVENT_CONFLICT":
		return ErrEventConflict
	case "SH_EVENT_CLOSED":
		return ErrEventClosed
	case "SH_EVENT_LATE":
		return ErrEventLate
	case "SH_JOB_EXISTS":
		return ErrJobExists
	case "SH_JOB_MISSING":
		return ErrJobMissing
	case "SH_JOB_NOT_FAILED":
		return queue.ErrJobNotFailed
	case "SH_TREE_NOT_ACTIVE":
		return queue.ErrJobNotActive
	case "SH_RESULT_MISSING":
		return ErrResultMissing
	}
	return fmt.Errorf("queue redis %s: %w", op, err)
}

func (s Store) ReadySignal() <-chan struct{} { return s.Wakeup.ReadySignal() }
func (s Store) SubscribeResult(id string) (<-chan struct{}, func()) {
	return s.Wakeup.SubscribeResult(id)
}

func (s Store) Transact(ctx context.Context, fn func(queue.Transaction) error) error {
	if s.Client == nil || fn == nil {
		return errors.New("queue redis: client and transaction callback are required")
	}
	tx := &storeTx{store: s}
	defer func() { tx.closed = true }()
	if err := fn(tx); err != nil {
		return err
	}
	if len(tx.updates) == 0 {
		return ctx.Err()
	}
	_, err := s.run(ctx, "commit", tx.updates)
	if err == nil {
		s.Wakeup.Notify()
	}
	return err
}

func (s Store) stage(ctx context.Context, transaction queue.Transaction, update request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, ok := transaction.(*storeTx)
	if !ok || tx == nil || tx.closed || tx.store != s {
		return errors.New("queue redis: transaction must belong to this store")
	}
	tx.updates = append(tx.updates, update)
	return nil
}

func validText(value string, max int) bool {
	return len(value) > 0 && len(value) <= max && utf8.ValidString(value)
}

func (s Store) Enqueue(ctx context.Context, tx queue.Transaction, job queue.Job) error {
	if !validText(job.ID, 128) || !validText(job.Kind, 255) || !validText(job.Version, 128) ||
		!validText(job.Subject, 255) || len(job.TraceParent) > 128 || len(job.TraceState) > 512 || job.ReadyAt.IsZero() {
		return errors.New("queue redis: invalid job")
	}
	r := record{
		ID: job.ID, Kind: job.Kind, Version: job.Version, Subject: job.Subject,
		TraceParent: job.TraceParent, TraceState: job.TraceState, Payload: job.Payload,
		State: "ready", ReadyAt: job.ReadyAt.UnixMilli(), ReplayCount: job.ReplayCount, Generation: job.Generation,
	}
	// Capture the queued payload as it exists at enqueue time.
	r.Payload = append([]byte{}, r.Payload...)
	return s.stage(ctx, tx, request{ID: job.ID, Job: &r, Payload: r.Payload})
}

func (s Store) list(ctx context.Context, op string, req request) ([]queue.Job, error) {
	reply, err := s.run(ctx, op, req)
	if err != nil {
		return nil, err
	}
	rows, ok := reply.([]interface{})
	if !ok {
		return nil, fmt.Errorf("queue redis %s: unexpected response %T", op, reply)
	}
	jobs := make([]queue.Job, 0, len(rows))
	for _, row := range rows {
		pair, ok := row.([]interface{})
		if !ok || len(pair) != 2 {
			return nil, fmt.Errorf("queue redis %s: unexpected record %T", op, row)
		}
		raw, metaOK := pair[0].(string)
		payload, payloadOK := pair[1].(string)
		if !metaOK || !payloadOK {
			return nil, fmt.Errorf("queue redis %s: invalid metadata or missing checkpoint", op)
		}
		var r record
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, fmt.Errorf("queue redis %s: decode job: %w", op, err)
		}
		r.Payload = []byte(payload)
		jobs = append(jobs, r.job())
	}
	return jobs, nil
}

func (s Store) Claim(ctx context.Context, kind, version string, limit int, lease time.Duration) ([]queue.Job, error) {
	if !validText(kind, 256) || !validText(version, 128) || limit < 1 || limit > 1000 || lease < time.Millisecond || lease > 24*time.Hour {
		return nil, errors.New("queue redis: invalid claim")
	}
	return s.list(ctx, "claim", request{ClaimID: rand.Text(), Kind: kind, Version: version, Limit: limit, Lease: lease.Milliseconds()})
}

func (s Store) Renew(ctx context.Context, job queue.Job, lease time.Duration) error {
	if lease < time.Millisecond || lease > 24*time.Hour {
		return errors.New("queue redis: invalid renewal lease")
	}
	return s.update(ctx, "renew", job, request{Lease: lease.Milliseconds()})
}

func (s Store) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if change.Spawn != nil {
		return s.applySpawn(ctx, job, change)
	}
	req, err := applyRequest(job, change)
	if err != nil {
		return err
	}
	_, err = s.run(ctx, "apply", req)
	if err == nil {
		s.Wakeup.NotifyApplied([]queue.ApplyItem{{Job: job, Transition: change}}, []error{nil})
	}
	return err
}

func applyRequest(job queue.Job, change queue.Transition) (request, error) {
	if !validText(job.ID, 128) || job.Fence == 0 {
		return request{}, errors.New("queue redis: invalid leased job")
	}
	if err := change.Validate(); err != nil {
		return request{}, err
	}
	if change.Effect != nil || change.Spawn != nil {
		return request{}, ErrUnsupportedEffect
	}
	req := request{ID: job.ID, Fence: job.Fence, Next: change.Next, Payload: change.Payload, Result: change.Result, KeepPayload: change.KeepPayload}
	if req.KeepPayload {
		req.Payload = nil
	}
	if change.Next != "" && !utf8.ValidString(change.Next) {
		return request{}, errors.New("queue redis: invalid next kind encoding")
	}
	if change.Wait != nil {
		if !utf8.ValidString(change.Wait.Key) {
			return request{}, errors.New("queue redis: invalid wait key encoding")
		}
		req.Key, req.Deadline = change.Wait.Key, change.Wait.Deadline.UnixMilli()
	}
	return req, nil
}

func (s Store) update(ctx context.Context, op string, job queue.Job, req request) error {
	_, err := s.updateResult(ctx, op, job, req)
	return err
}

func (s Store) updateResult(ctx context.Context, op string, job queue.Job, req request) (any, error) {
	if !validText(job.ID, 128) || job.Fence == 0 {
		return nil, errors.New("queue redis: invalid leased job")
	}
	req.ID, req.Fence = job.ID, job.Fence
	return s.run(ctx, op, req)
}

func (s Store) ReleaseUnstarted(ctx context.Context, job queue.Job) error {
	err := s.update(ctx, "release_unstarted", job, request{})
	if err == nil {
		s.Wakeup.Notify()
	}
	return err
}

func (s Store) Retry(ctx context.Context, job queue.Job, readyAt time.Time, cause error) error {
	if cause == nil || readyAt.IsZero() {
		return errors.New("queue redis: retry requires a ready time and cause")
	}
	return s.update(ctx, "retry", job, request{ReadyAt: readyAt.UnixMilli(), Cause: cause.Error()})
}

func (s Store) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("queue redis: failure cause is required")
	}
	return s.update(ctx, "fail", job, request{Cause: cause.Error()})
}

func (s Store) EmitEvent(ctx context.Context, tx queue.Transaction, jobID, key string, payload []byte) error {
	if !validText(jobID, 128) || !validText(key, 255) {
		return errors.New("queue redis: invalid callback")
	}
	return s.stage(ctx, tx, request{ID: jobID, Key: key, Payload: append([]byte{}, payload...)})
}

func (s Store) Event(ctx context.Context, jobID, key string, deadline time.Time) ([]byte, error) {
	payload, err := s.EventWithDeadline(ctx, jobID, key, deadline)
	if errors.Is(err, queue.ErrEventExpired) {
		return nil, queue.ErrEventPending
	}
	return payload, err
}

// EventWithDeadline uses Redis server time for the pending/expired decision.
func (s Store) EventWithDeadline(ctx context.Context, jobID, key string, deadline time.Time) ([]byte, error) {
	if !validText(jobID, 128) || !validText(key, 255) || deadline.IsZero() {
		return nil, errors.New("queue redis: invalid callback lookup")
	}
	return s.readPayload(ctx, "event", request{ID: jobID, Key: key, Deadline: deadline.UnixMilli()})
}

func (s Store) readPayload(ctx context.Context, op string, req request) ([]byte, error) {
	reply, err := s.run(ctx, op, req)
	if err != nil {
		return nil, err
	}
	payload, ok := reply.(string)
	if !ok {
		return nil, fmt.Errorf("queue redis %s: unexpected response %T", op, reply)
	}
	return []byte(payload), nil
}

func (s Store) LoadResult(ctx context.Context, jobID string, target any, decode func([]byte, any) error) error {
	if !validText(jobID, 128) || target == nil || decode == nil {
		return errors.New("queue redis: job ID and result target are required")
	}
	payload, err := s.readPayload(ctx, "result", request{ID: jobID})
	if err != nil {
		if errors.Is(err, ErrResultMissing) {
			return errors.Join(queue.ErrResultPending, err)
		}
		return err
	}
	return decode(payload, target)
}

func (s Store) Failed(ctx context.Context, kind, version, afterID string, limit int) ([]queue.Job, error) {
	if !validText(kind, 256) || !validText(version, 128) || !utf8.ValidString(afterID) || limit < 1 || limit > 100 {
		return nil, errors.New("queue redis: invalid failed-job query")
	}
	return s.list(ctx, "failed", request{Kind: kind, Version: version, After: afterID, Limit: limit})
}

func (s Store) ReplayFailed(ctx context.Context, kind, version, jobID string, readyAt time.Time) error {
	if !validText(kind, 256) || !validText(version, 128) || !validText(jobID, 128) || readyAt.IsZero() {
		return errors.New("queue redis: invalid failed-job replay")
	}
	_, err := s.run(ctx, "replay", request{ID: jobID, Kind: kind, Version: version, ReadyAt: readyAt.UnixMilli()})
	return err
}

// PurgeCompleted removes at most limit completed jobs, their results and
// callback inboxes. IDs must never be reused after deletion. Active and
// failed jobs are not eligible. A cutoff after Redis server time is clamped.
func (s Store) PurgeCompleted(ctx context.Context, before time.Time, limit int) (int, error) {
	if before.IsZero() || limit < 1 || limit > 1000 {
		return 0, errors.New("queue redis: invalid completed purge")
	}
	reply, err := s.run(ctx, "purge", request{ReadyAt: before.UnixMilli(), Limit: limit})
	if err != nil {
		return 0, err
	}
	n, ok := reply.(int64)
	if !ok {
		return 0, fmt.Errorf("queue redis: unexpected purge response %T", reply)
	}
	return int(n), nil
}

// RunRetention periodically removes one bounded batch of completed jobs.
// Enable only when result and callback retention requirements allow deletion
// and job IDs are globally unique. Cancel ctx to stop the maintenance loop.
func (s Store) RunRetention(ctx context.Context, retention, interval time.Duration, batch int) error {
	if retention <= 0 || interval <= 0 || batch < 1 || batch > 1000 {
		return errors.New("queue redis: invalid retention configuration")
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			if _, err := s.PurgeCompleted(ctx, now.Add(-retention), batch); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		}
	}
}

// ApplyBatch pipelines independent atomic Lua transitions in bounded chunks.
// On NOSCRIPT only, retry the command via the normal script loader; other
// transport failures may have committed and are left for lease recovery.
func (s Store) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	return s.applyBatch(ctx, items, false)
}

// ApplyChildBatch pipelines independently fenced child transitions. Each
// terminal script commits the queue checkpoint and join receipt together.
// Keep nested spawns and repeated IDs ordered by flushing before them.
func (s Store) ApplyChildBatch(ctx context.Context, items []queue.ApplyItem) []error {
	out := make([]error, len(items))
	for start := 0; start < len(items); {
		item := items[start]
		if item.Transition.Spawn != nil || item.Transition.Effect != nil {
			out[start] = s.ApplyChild(ctx, item.Job, item.Transition)
			start++
			continue
		}
		end := start + 1
		size := len(item.Transition.Result) + len(item.Transition.Payload)
		seen := map[string]bool{item.Job.ID: true}
		for end < len(items) && end-start < 64 {
			next := items[end]
			n := len(next.Transition.Result) + len(next.Transition.Payload)
			if next.Transition.Spawn != nil || next.Transition.Effect != nil || seen[next.Job.ID] || size > 1<<20 || n > 1<<20-size {
				break
			}
			seen[next.Job.ID] = true
			size += n
			end++
		}
		if end-start == 1 {
			out[start] = s.ApplyChild(ctx, item.Job, item.Transition)
		} else {
			copy(out[start:end], s.applyBatch(ctx, items[start:end], true))
		}
		start = end
	}
	return out
}

func (s Store) applyBatch(ctx context.Context, items []queue.ApplyItem, children bool) []error {
	out := make([]error, len(items))
	if s.Client == nil {
		for i := range out {
			out[i] = errors.New("queue redis: client is required")
		}
		return out
	}
	for start := 0; start < len(items); start += 64 {
		end := min(start+64, len(items))
		pipe := s.Client.Pipeline()
		cmds := make(map[int]*redis.Cmd, end-start)
		requests := make(map[int]request, end-start)
		ops := make(map[int]string, end-start)
		for i := start; i < end; i++ {
			req, err := applyRequest(items[i].Job, items[i].Transition)
			if err != nil {
				out[i] = err
				continue
			}
			body, err := json.Marshal(req)
			if err != nil {
				out[i] = err
				continue
			}
			op := "apply"
			if children && items[i].Transition.Complete {
				op = "child_apply"
			}
			requests[i], ops[i] = req, op
			cmds[i] = pipe.EvalSha(ctx, storeScript.Hash(), []string{s.root()}, op, body, req.Payload, req.Result)
		}
		if len(cmds) == 0 {
			continue
		}
		_, execErr := pipe.Exec(ctx)
		// Iterate in submission order, including cache-miss fallbacks.
		for i := start; i < end; i++ {
			cmd, ok := cmds[i]
			if !ok {
				continue
			}
			err := cmd.Err()
			if err != nil && strings.HasPrefix(strings.TrimPrefix(err.Error(), "ERR "), "NOSCRIPT") {
				_, out[i] = s.run(ctx, ops[i], requests[i])
				continue
			}
			// Per-command errors are authoritative after a Redis reply. A
			// transport failure can leave a command outcome unknown.
			if err == nil && cmd.Val() == nil && execErr != nil {
				err = execErr
			}
			out[i] = storeError(ops[i], err)
		}
	}
	s.Wakeup.NotifyApplied(items, out)
	return out
}

// applySpawn uses the same fenced Lua transaction as Apply. All validation
// and key-type checks precede any writes. Standalone Redis only.
func (s Store) applySpawn(ctx context.Context, job queue.Job, change queue.Transition) error {
	if err := change.Validate(); err != nil {
		return err
	}
	spawn := change.Spawn
	if !validGroupID(spawn.GroupID) {
		return errors.New("queue redis: invalid group ID")
	}
	change.Spawn = nil
	req, err := applyRequest(job, change)
	if err != nil {
		return err
	}
	req.GroupID = spawn.GroupID
	req.Policy = spawn.Policy
	req.Quorum, err = queue.JoinThreshold(spawn.Policy, spawn.Quorum, len(spawn.Children))
	if err != nil {
		return err
	}
	tx := &storeTx{store: s}
	size := len(change.Payload)
	for i, child := range spawn.Children {
		if child.ID != fmt.Sprintf("child:%s:%d", req.GroupID, i) || child.ID == job.ID {
			return errors.New("queue redis: invalid child identity")
		}
		size += len(child.Payload)
		if size > 16<<20 {
			return errors.New("queue redis: spawn payload exceeds 16 MiB")
		}
		if err := s.Enqueue(ctx, tx, child); err != nil {
			return err
		}
		if spawn.BatchKind != "" && (child.Version != spawn.Children[0].Version || child.Kind == spawn.BatchKind ||
			!strings.HasPrefix(child.Kind, strings.TrimSuffix(spawn.BatchKind, "~join-run"))) {
			return errors.New("queue redis: invalid leased child route")
		}
	}
	for _, u := range tx.updates {
		req.Children = append(req.Children, *u.Job)
		req.ChildPayloads = append(req.ChildPayloads, u.Payload)
	}
	if spawn.BatchKind != "" {
		lease := queue.Job{ID: batchJobID(spawn.GroupID), Subject: spawn.GroupID, Kind: spawn.BatchKind,
			Version: spawn.Children[0].Version, ReadyAt: spawn.Children[0].ReadyAt}
		for _, child := range spawn.Children[1:] {
			if child.ReadyAt.Before(lease.ReadyAt) {
				lease.ReadyAt = child.ReadyAt
			}
		}
		if err := s.Enqueue(ctx, tx, lease); err != nil {
			return err
		}
		req.BatchJob = tx.updates[len(tx.updates)-1].Job
	}
	_, err = s.run(ctx, "spawn", req)
	if err == nil {
		s.Wakeup.Notify()
	}
	return err
}

func validGroupID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// ApplyChild is used only by a dedicated child worker. A nested spawn is
// supported; a terminal transition updates the join receipt atomically.
func (s Store) ApplyChild(ctx context.Context, job queue.Job, change queue.Transition) error {
	if !change.Complete {
		return s.Apply(ctx, job, change)
	}
	req, err := applyRequest(job, change)
	if err != nil {
		return err
	}
	_, err = s.run(ctx, "child_apply", req)
	if err == nil {
		s.Wakeup.NotifyResult(job.ID)
		s.Wakeup.Notify()
	}
	return err
}
func (s Store) FailChild(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("queue redis: failure cause required")
	}
	reason := cause.Error()
	if len(reason) > 2048 {
		reason = reason[:2048]
	}
	err := s.update(ctx, "child_fail", job, request{Cause: reason})
	if err == nil {
		s.Wakeup.Notify()
	}
	return err
}

// JoinReceipts returns the full immutable ordered set after every member
// terminates. The parent identity must match the persisted group.
func (s Store) JoinReceipts(ctx context.Context, parent, group string) ([]queue.ChildReceipt, error) {
	if !validText(parent, 128) || !validGroupID(group) {
		return nil, errors.New("queue redis: invalid join lookup")
	}
	reply, err := s.run(ctx, "join_results", request{ID: parent, GroupID: group})
	if err != nil {
		return nil, err
	}
	return parseReceipts(reply)
}
func parseReceipts(reply any) ([]queue.ChildReceipt, error) {
	rows, ok := reply.([]interface{})
	if !ok {
		return nil, errors.New("queue redis: invalid join response")
	}
	out := make([]queue.ChildReceipt, len(rows))
	for i, row := range rows {
		fields, ok := row.([]interface{})
		if !ok || len(fields) != 6 {
			return nil, errors.New("queue redis: invalid receipt")
		}
		id, a := fields[0].(string)
		failed, b := fields[1].(int64)
		reason, c := fields[2].(string)
		payload, d := fields[3].(string)
		cancelled, e := fields[4].(int64)
		index, f := fields[5].(int64)
		if !a || !b || !c || !d || !e || !f {
			return nil, errors.New("queue redis: invalid receipt fields")
		}
		out[i] = queue.ChildReceipt{ID: id, Index: int(index), Failed: failed == 1, Cancelled: cancelled == 1, Error: reason, Payload: []byte(payload)}
	}
	return out, nil
}

// JoinReceiptsAfter returns a completion-ordered immutable receipt delta and
// its high-water mark from a single Redis script snapshot.
func (s Store) JoinReceiptsAfter(ctx context.Context, parent, group string, after int) (int, bool, []queue.ChildReceipt, error) {
	if !validText(parent, 128) || !validGroupID(group) || after < 0 || after > 1000 {
		return 0, false, nil, errors.New("queue redis: invalid receipt cursor")
	}
	reply, err := s.run(ctx, "join_receipts_after", request{ID: parent, GroupID: group, Cursor: after})
	if err != nil {
		return 0, false, nil, err
	}
	fields, ok := reply.([]interface{})
	if !ok || len(fields) != 3 {
		return 0, false, nil, errors.New("queue redis: invalid receipt page")
	}
	cursor, a := fields[0].(int64)
	finished, b := fields[1].(int64)
	if !a || !b || cursor < int64(after) || cursor > 1000 || (finished != 0 && finished != 1) {
		return 0, false, nil, errors.New("queue redis: invalid receipt watermark")
	}
	rows, err := parseReceipts(fields[2])
	if err != nil {
		return 0, false, nil, err
	}
	if int(cursor)-after != len(rows) {
		return 0, false, nil, errors.New("queue redis: incomplete receipt page")
	}
	for _, row := range rows {
		if row.Index < 0 || row.Index >= 1000 || row.ID != fmt.Sprintf("child:%s:%d", group, row.Index) {
			return 0, false, nil, errors.New("queue redis: inconsistent receipt identity")
		}
	}
	return int(cursor), finished == 1, rows, nil
}

// CancelGroup atomically revokes unfinished direct child leases and records
// immutable cancellation receipts. It does not cancel external operations.
func (s Store) CancelGroup(ctx context.Context, parent, group, reason string) (int, error) {
	if !validText(parent, 128) || !validGroupID(group) || !validText(reason, 2048) {
		return 0, errors.New("queue redis: invalid cancellation")
	}
	reply, err := s.run(ctx, "cancel_group", request{ID: parent, GroupID: group, Cause: reason})
	if err != nil {
		return 0, err
	}
	n, ok := reply.(int64)
	if !ok {
		return 0, errors.New("queue redis: invalid cancellation response")
	}
	if n > 0 {
		s.Wakeup.Notify()
	}
	return int(n), nil
}

// JoinDecision returns the immutable early-decision snapshot.
func (s Store) JoinDecision(ctx context.Context, parent, group string) (bool, []queue.ChildReceipt, error) {
	if !validText(parent, 128) || !validGroupID(group) {
		return false, nil, errors.New("queue redis: invalid decision lookup")
	}
	reply, err := s.run(ctx, "join_decision", request{ID: parent, GroupID: group})
	if err != nil {
		return false, nil, err
	}
	fields, ok := reply.([]interface{})
	if !ok || len(fields) != 2 {
		return false, nil, errors.New("queue redis: invalid decision response")
	}
	satisfied, ok := fields[0].(int64)
	if !ok {
		return false, nil, errors.New("queue redis: invalid decision status")
	}
	rows, err := parseReceipts(fields[1])
	return satisfied == 1, rows, err
}

// ReleaseJoinGroup removes terminal join metadata and preserves ordinary
// result lookup for children that have not been purged.
func (s Store) ReleaseJoinGroup(ctx context.Context, parent, group string) (bool, error) {
	if !validText(parent, 128) || !validGroupID(group) {
		return false, errors.New("queue redis: invalid group identity")
	}
	reply, err := s.run(ctx, "release_group", request{ID: parent, GroupID: group})
	if err != nil {
		return false, err
	}
	n, ok := reply.(int64)
	if !ok || (n != 0 && n != 1) {
		return false, errors.New("queue redis: invalid release reply")
	}
	return n == 1, nil
}

var ErrJoinBusy = errors.New("queue redis: group or parent not terminal")
