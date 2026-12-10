// Package gorm adapts GORM transactions and models to the generic queue store.
package gorm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/src/queue"
)

var (
	ErrEventClosed   = errors.New("queue gorm: workflow is terminal")
	ErrEventConflict = errors.New("queue gorm: event payload conflicts with prior delivery")
	ErrEventLate     = errors.New("queue gorm: event arrived after its deadline")
)

var identifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

type Store struct {
	DB           *gorm.DB
	Tables       queue.TableNames
	EnableOutbox bool
	Wakeup       *queue.Wakeup // optional shared in-process commit hints
}

var (
	_ queue.Store             = Store{}
	_ queue.BatchApplier      = Store{}
	_ queue.BatchEnqueuer     = Store{}
	_ queue.BatchRenewer      = Store{}
	_ queue.ContinuationStore = Store{}
	_ queue.Events            = Store{}
	_ queue.TableScopedStore  = Store{}
	_ queue.TableInitializer  = Store{}
	_ queue.ResultReader      = Store{}
	_ queue.RecoveryStore     = Store{}
	_ queue.OutboxStore       = Store{}
	_ queue.OutboxStatus      = Store{}
)

type jobRow struct {
	ID          string    `gorm:"primaryKey;size:128"`
	Kind        string    `gorm:"size:255;index:,composite:queue_ready,priority:1"`
	Version     string    `gorm:"size:128;index:,composite:queue_ready,priority:2"`
	Subject     string    `gorm:"size:255"`
	TraceParent string    `gorm:"size:128"`
	TraceState  string    `gorm:"size:512"`
	Payload     []byte    `gorm:"not null"`
	State       string    `gorm:"size:16;index:,composite:queue_ready,priority:3"`
	ReadyAt     time.Time `gorm:"index:,composite:queue_ready,priority:4"`
	LeaseUntil  *time.Time
	Fence       uint64 `gorm:"not null;default:0"`
	Attempt     int    `gorm:"not null;default:0"`
	ReplayCount int    `gorm:"not null;default:0"`
	Generation  uint64 `gorm:"not null;default:0"`
	LastError   string `gorm:"type:text"`
	WaitKey     string `gorm:"size:255"`
	WaitUntil   *time.Time
}

type eventRow struct {
	ID         uint64    `gorm:"primaryKey;autoIncrement"`
	JobID      string    `gorm:"size:128;uniqueIndex:,composite:queue_event,priority:1"`
	EventKey   string    `gorm:"size:255;uniqueIndex:,composite:queue_event,priority:2"`
	Payload    []byte    `gorm:"not null"`
	ReceivedAt time.Time `gorm:"not null"`
}

type resultRow struct {
	JobID   string `gorm:"primaryKey;size:128"`
	Payload []byte `gorm:"not null"`
}

type outboxRow struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement"`
	JobID       string    `gorm:"size:128;index:,composite:queue_outbox,priority:1"`
	Kind        string    `gorm:"size:255"`
	Version     string    `gorm:"size:128"`
	AvailableAt time.Time `gorm:"index:,composite:queue_outbox,priority:2"`
	Fence       uint64    `gorm:"not null;default:0"`
	LeaseUntil  *time.Time
}

func (s Store) ReadySignal() <-chan struct{} { return s.Wakeup.ReadySignal() }

func (s Store) SubscribeResult(id string) (<-chan struct{}, func()) {
	return s.Wakeup.SubscribeResult(id)
}

func (s Store) OutboxEnabled() bool { return s.EnableOutbox }

func (s Store) names() (queue.TableNames, error) {
	t := s.Tables
	if t.Jobs == "" {
		t.Jobs = "workflow_jobs"
	}
	if t.Events == "" {
		t.Events = strings.TrimSuffix(t.Jobs, "_jobs") + "_events"
	}
	if t.Results == "" {
		t.Results = strings.TrimSuffix(t.Jobs, "_jobs") + "_results"
	}
	if t.Outbox == "" {
		t.Outbox = strings.TrimSuffix(t.Jobs, "_jobs") + "_outbox"
	}
	for _, name := range []string{t.Jobs, t.Events, t.Results, t.Outbox} {
		if !identifier.MatchString(name) {
			return queue.TableNames{}, fmt.Errorf("queue gorm: invalid table name %q", name)
		}
	}
	seen := make(map[string]bool, 4)
	for _, name := range []string{t.Jobs, t.Events, t.Results, t.Outbox} {
		if seen[name] {
			return queue.TableNames{}, errors.New("queue gorm: table names must be distinct")
		}
		seen[name] = true
	}
	return t, nil
}

func (s Store) WithTables(tables queue.TableNames) (queue.Store, error) {
	copy := s
	copy.Tables = tables
	if _, err := copy.names(); err != nil {
		return nil, err
	}
	return copy, nil
}

func (s Store) EnsureTables(ctx context.Context) error {
	if s.DB == nil {
		return errors.New("queue gorm: database is required")
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	db := s.DB.WithContext(ctx)
	if err = db.Table(t.Jobs).AutoMigrate(&jobRow{}); err != nil {
		return err
	}
	if err = db.Table(t.Events).AutoMigrate(&eventRow{}); err != nil {
		return err
	}
	if err = db.Table(t.Results).AutoMigrate(&resultRow{}); err != nil {
		return err
	}
	if s.EnableOutbox {
		return db.Table(t.Outbox).AutoMigrate(&outboxRow{})
	}
	return nil
}

func (s Store) Transact(ctx context.Context, fn func(queue.Transaction) error) error {
	if s.DB == nil || fn == nil {
		return errors.New("queue gorm: database and transaction callback are required")
	}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return fn(tx) })
	if err == nil {
		s.Wakeup.Notify()
	}
	return err
}

func (s Store) ClaimOutbox(ctx context.Context, limit int, lease time.Duration) ([]queue.OutboxMessage, error) {
	if !s.EnableOutbox || s.DB == nil || limit < 1 || limit > 1000 || lease < time.Millisecond || lease > 24*time.Hour {
		return nil, errors.New("queue gorm: invalid outbox claim")
	}
	t, err := s.names()
	if err != nil {
		return nil, err
	}
	var messages []queue.OutboxMessage
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		var rows []outboxRow
		query := tx.Table(t.Outbox).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("available_at <= ? AND (lease_until IS NULL OR lease_until <= ?)", now, now).Order("id").Limit(limit)
		if err := query.Find(&rows).Error; err != nil {
			return err
		}
		until := now.Add(lease)
		for start := 0; start < len(rows); start += 100 {
			end := min(start+100, len(rows))
			conditions := make([]string, 0, end-start)
			args := make([]any, 0, 2*(end-start))
			for _, row := range rows[start:end] {
				conditions = append(conditions, "(id = ? AND fence = ?)")
				args = append(args, row.ID, row.Fence)
			}
			result := tx.Table(t.Outbox).Where(strings.Join(conditions, " OR "), args...).
				Updates(map[string]any{"fence": gorm.Expr("fence + 1"), "lease_until": until})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(end-start) {
				return queue.ErrLeaseLost
			}
		}
		messages = make([]queue.OutboxMessage, 0, len(rows))
		for _, row := range rows {
			messages = append(messages, queue.OutboxMessage{ID: row.ID, Fence: row.Fence + 1, JobID: row.JobID, Kind: row.Kind, Version: row.Version})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return messages, nil
}

func (s Store) AckOutbox(ctx context.Context, message queue.OutboxMessage) error {
	if !s.EnableOutbox || s.DB == nil || message.ID == 0 || message.Fence == 0 {
		return errors.New("queue gorm: invalid outbox acknowledgment")
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	result := s.DB.WithContext(ctx).Table(t.Outbox).Where("id = ? AND fence = ? AND lease_until > ?", message.ID, message.Fence, time.Now().UTC()).Delete(&outboxRow{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return queue.ErrLeaseLost
	}
	return nil
}

func (s Store) Enqueue(ctx context.Context, transaction queue.Transaction, job queue.Job) error {
	tx, err := gormTx(transaction)
	if err != nil {
		return err
	}
	if err := validateJob(job); err != nil {
		return err
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	job.ReadyAt = job.ReadyAt.UTC()
	tx = tx.WithContext(ctx)
	if err = tx.Table(t.Jobs).Create(jobToRow(job)).Error; err != nil {
		return err
	}
	if s.EnableOutbox {
		return tx.Table(t.Outbox).Create(&outboxRow{JobID: job.ID, Kind: job.Kind, Version: job.Version, AvailableAt: job.ReadyAt}).Error
	}
	return nil
}

var kindPatternEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func kindPredicate(kind string) (string, string) {
	if prefix, wildcard := strings.CutSuffix(kind, ".*"); wildcard {
		return "kind LIKE ? ESCAPE '!'", kindPatternEscaper.Replace(prefix) + ".%"
	}
	return "kind = ?", kind
}

const claimable = " AND version = ? AND ((state = ? AND ready_at <= ?) OR (state = ? AND lease_until <= ?))"

func (s Store) Claim(ctx context.Context, kind, version string, limit int, lease time.Duration) ([]queue.Job, error) {
	if s.DB == nil || kind == "" || version == "" || limit < 1 || limit > 1000 || lease < time.Millisecond || lease > 24*time.Hour {
		return nil, errors.New("queue gorm: invalid claim")
	}
	t, err := s.names()
	if err != nil {
		return nil, err
	}
	if s.DB.Dialector.Name() == "postgres" {
		return claimPostgres(s.DB.WithContext(ctx), t.Jobs, kind, version, limit, lease)
	}
	var jobs []queue.Job
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		var rows []jobRow
		kindClause, kindArg := kindPredicate(kind)
		query := tx.Table(t.Jobs).Select("id", "kind", "version", "subject", "trace_parent", "trace_state", "payload", "state", "ready_at", "lease_until", "fence", "attempt", "replay_count", "generation", "wait_key", "wait_until").Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(kindClause+claimable, kindArg, version, "ready", now, "running", now).
			Order("ready_at, id").Limit(limit)
		if err := query.Find(&rows).Error; err != nil {
			return err
		}
		// Rows were locked by the claim query. Keep each fence predicate
		// while updating a bounded chunk in a single statement.
		until := now.Add(lease)
		for start := 0; start < len(rows); start += 100 {
			end := min(start+100, len(rows))
			conditions := make([]string, 0, end-start)
			args := make([]any, 0, 3*(end-start))
			for _, row := range rows[start:end] {
				conditions = append(conditions, "(id = ? AND fence = ? AND state = ?)")
				args = append(args, row.ID, row.Fence, row.State)
			}
			result := tx.Table(t.Jobs).Where(strings.Join(conditions, " OR "), args...).
				Updates(map[string]any{"state": "running", "fence": gorm.Expr("fence + 1"), "attempt": gorm.Expr("attempt + 1"), "lease_until": until})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(end-start) {
				return queue.ErrLeaseLost
			}
		}
		jobs = make([]queue.Job, 0, len(rows))
		for _, row := range rows {
			row.State, row.Fence, row.Attempt, row.LeaseUntil = "running", row.Fence+1, row.Attempt+1, &until
			jobs = append(jobs, rowToJob(row))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

func (s Store) Renew(ctx context.Context, job queue.Job, lease time.Duration) error {
	if s.DB == nil || job.ID == "" || job.Fence == 0 || lease < time.Millisecond || lease > 24*time.Hour {
		return errors.New("queue gorm: invalid renewal")
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	return renewFenced(s.DB.WithContext(ctx), t.Jobs, job, lease, time.Now().UTC())
}

// A matched renewal may be a no-op at the stored timestamp precision.
// Some drivers report changed rather than matched rows. Only on a zero
// update, recheck the live fence; never weaken expiry or identity checks.
func renewFenced(tx *gorm.DB, table string, job queue.Job, lease time.Duration, now time.Time) error {
	rows, err := fencedUpdate(tx, table, "lease_until = ?", []any{now.Add(lease)}, job, now)
	if err != nil {
		return err
	}
	if rows == 1 {
		return nil
	}
	if rows != 0 {
		return queue.ErrLeaseLost
	}
	var matched []struct{ ID string }
	err = tx.Table(table).Select("id").Where("id = ? AND state = ? AND fence = ? AND lease_until > ?", job.ID, "running", job.Fence, time.Now().UTC()).Limit(1).Find(&matched).Error
	if err != nil {
		return err
	}
	if len(matched) != 1 {
		return queue.ErrLeaseLost
	}
	return nil
}

func (s Store) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	err := s.apply(ctx, job, change)
	if err == nil {
		if change.Complete && change.Effect == nil {
			s.Wakeup.NotifyResult(job.ID)
		} else {
			s.Wakeup.NotifyApplied([]queue.ApplyItem{{Job: job, Transition: change}}, []error{nil})
		}
	}
	return err
}

// apply commits one transition without publishing a local hint. Batch
// callers publish once after all acknowledged outcomes are known.
func (s Store) apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if s.DB == nil || job.ID == "" || job.Fence == 0 {
		return errors.New("queue gorm: invalid transition job")
	}
	if change.Spawn != nil {
		return errors.New("queue gorm: structured spawn requires an orchestration adapter")
	}
	if err := change.Validate(); err != nil {
		return err
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	if change.Wait == nil && !s.EnableOutbox {
		if change.Effect == nil {
			db := s.DB.WithContext(ctx)
			if !change.Complete || len(change.Result) == 0 {
				_, err := applyDirect(db, t, job, change)
				return err
			}
			if db.Dialector.Name() == "postgres" {
				return completePostgres(db, t, job, change.Result)
			}
		}
		// UPDATE itself locks and fences the row. No payload read is needed
		// before a Next or Complete; effects remain in the same transaction.
		return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			row, err := applyDirect(tx, t, job, change)
			if err != nil {
				return err
			}
			if row != nil {
				if err := insertResults(tx, t.Results, []resultRow{*row}); err != nil {
					return err
				}
			}
			if change.Effect != nil {
				return change.Effect(tx)
			}
			return nil
		})
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current jobRow
		// Wait/outbox needs the row lock and dispatch metadata, not the
		// full job. Read the existing checkpoint only for equality comparison
		// when the caller actually supplies changed state.
		columns := []string{"kind", "version"}
		if !change.KeepPayload && !change.Complete {
			columns = append(columns, "payload")
		}
		err := tx.Table(t.Jobs).Select(columns).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND state = ? AND fence = ? AND lease_until > ?", job.ID, "running", job.Fence, time.Now().UTC()).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return queue.ErrLeaseLost
		}
		if err != nil {
			return err
		}
		updates := map[string]any{"state": "ready", "lease_until": nil, "attempt": 0, "last_error": "", "wait_key": "", "wait_until": nil}
		var dispatchAt time.Time
		dispatch := false
		switch {
		case change.Next != "":
			updates["kind"] = change.Next
			updates["generation"] = gorm.Expr("generation + 1")
			if !change.KeepPayload && !bytes.Equal(current.Payload, change.Payload) {
				updates["payload"] = change.Payload
			}
			dispatchAt, dispatch = time.Now().UTC(), true
			updates["ready_at"], updates["fence"] = dispatchAt, gorm.Expr("fence + 1")
		case change.Wait != nil:
			deadline := change.Wait.Deadline.UTC()
			readyAt := deadline
			var early int64
			if err := tx.Table(t.Events).Where("job_id = ? AND event_key = ? AND received_at <= ?", job.ID, change.Wait.Key, deadline).Count(&early).Error; err != nil {
				return err
			}
			if early > 0 {
				readyAt = time.Now().UTC()
			}
			dispatchAt, dispatch = readyAt, true
			updates["ready_at"], updates["fence"] = readyAt, gorm.Expr("fence + 1")
			updates["wait_key"], updates["wait_until"] = change.Wait.Key, deadline
			if !change.KeepPayload && !bytes.Equal(current.Payload, change.Payload) {
				updates["payload"] = change.Payload
			}
		case change.Complete:
			updates["state"] = "done"
			updates["payload"] = []byte{}
			if len(change.Result) > 0 {
				if err := tx.Table(t.Results).Create(&resultRow{JobID: job.ID, Payload: change.Result}).Error; err != nil {
					return err
				}
			}
		}
		result := tx.Table(t.Jobs).Where("id = ? AND state = ? AND fence = ? AND lease_until > ?", job.ID, "running", job.Fence, time.Now().UTC()).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return queue.ErrLeaseLost
		}
		if dispatch && s.EnableOutbox {
			nextKind := current.Kind
			if change.Next != "" {
				nextKind = change.Next
			}
			if err := tx.Table(t.Outbox).Create(&outboxRow{JobID: job.ID, Kind: nextKind, Version: current.Version, AvailableAt: dispatchAt}).Error; err != nil {
				return err
			}
		}
		if change.Effect != nil {
			return change.Effect(tx)
		}
		return nil
	})
}

// ReleaseUnstarted preserves the checkpoint and undoes only the claim's
// attempt increment. A stale or expired lease cannot release a newer claim.
func (s Store) ReleaseUnstarted(ctx context.Context, job queue.Job) (err error) {
	if s.DB == nil || job.ID == "" || job.Fence == 0 {
		return errors.New("queue gorm: invalid release")
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	defer func() {
		if err == nil {
			s.Wakeup.Notify()
		}
	}()
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		result := tx.Table(t.Jobs).Where("id = ? AND state = ? AND fence = ? AND lease_until > ? AND attempt > 0", job.ID, "running", job.Fence, now).
			Updates(map[string]any{"state": "ready", "ready_at": now, "lease_until": nil, "fence": gorm.Expr("fence + 1"), "attempt": gorm.Expr("attempt - 1")})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return queue.ErrLeaseLost
		}
		if s.EnableOutbox {
			var row jobRow
			if err := tx.Table(t.Jobs).Select("kind, version").Where("id = ?", job.ID).Take(&row).Error; err != nil {
				return err
			}
			return tx.Table(t.Outbox).Create(&outboxRow{JobID: job.ID, Kind: row.Kind, Version: row.Version, AvailableAt: now}).Error
		}
		return nil
	})
}

func (s Store) Retry(ctx context.Context, job queue.Job, ready time.Time, cause error) error {
	if cause == nil {
		return errors.New("queue gorm: retry cause is required")
	}
	return s.setFailureState(ctx, job, "ready", ready, cause, nil)
}

func (s Store) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("queue gorm: failure cause is required")
	}
	return s.setFailureState(ctx, job, "failed", time.Time{}, cause, nil)
}

// FailWithEffect atomically persists a terminal failure and an adapter-native
// database effect. Existing Fail and Retry calls take the same ordinary path.
func (s Store) FailWithEffect(ctx context.Context, job queue.Job, cause error, effect func(queue.Transaction) error) error {
	if cause == nil || effect == nil {
		return errors.New("queue gorm: failure cause and effect required")
	}
	return s.setFailureState(ctx, job, "failed", time.Time{}, cause, effect)
}

func (s Store) setFailureState(ctx context.Context, job queue.Job, state string, ready time.Time, cause error, effect func(queue.Transaction) error) error {
	if s.DB == nil || job.ID == "" || job.Fence == 0 || state != "ready" && state != "failed" || state == "ready" && ready.IsZero() {
		return errors.New("queue gorm: invalid failure transition")
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	values := map[string]any{"state": state, "lease_until": nil, "last_error": cause.Error()}
	if !ready.IsZero() {
		values["ready_at"] = ready.UTC()
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Table(t.Jobs).Where("id = ? AND state = ? AND fence = ? AND lease_until > ?", job.ID, "running", job.Fence, time.Now().UTC()).Updates(values)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return queue.ErrLeaseLost
		}
		if effect != nil {
			if err := effect(tx); err != nil {
				return err
			}
		}
		if state == "ready" && s.EnableOutbox {
			var row jobRow
			if err := tx.Table(t.Jobs).Select("kind, version").Where("id = ?", job.ID).Take(&row).Error; err != nil {
				return err
			}
			return tx.Table(t.Outbox).Create(&outboxRow{JobID: job.ID, Kind: row.Kind, Version: row.Version, AvailableAt: ready.UTC()}).Error
		}
		return nil
	})
}

func (s Store) Event(ctx context.Context, jobID, key string, deadline time.Time) ([]byte, error) {
	if s.DB == nil || jobID == "" || key == "" || deadline.IsZero() {
		return nil, errors.New("queue gorm: invalid event lookup")
	}
	t, err := s.names()
	if err != nil {
		return nil, err
	}
	var row eventRow
	err = s.DB.WithContext(ctx).Table(t.Events).Select("payload").Where("job_id = ? AND event_key = ? AND received_at <= ?", jobID, key, deadline.UTC()).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, queue.ErrEventPending
	}
	return row.Payload, err
}

func (s Store) EmitEvent(ctx context.Context, transaction queue.Transaction, jobID, key string, payload []byte) error {
	if jobID == "" || len(jobID) > 128 || key == "" || len(key) > 255 {
		return errors.New("queue gorm: invalid event")
	}
	tx, err := gormTx(transaction)
	if err != nil {
		return err
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	// Callback delivery only needs scheduling metadata, never the job's
	// checkpoint. Keep the same lock order and transaction as Apply/Wait.
	tx = tx.WithContext(ctx)
	var job jobRow
	if err = tx.Table(t.Jobs).Select("id", "state", "wait_key", "wait_until", "kind", "version").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", jobID).Take(&job).Error; err != nil {
		return err
	}
	var prior eventRow
	err = tx.Table(t.Events).Select("payload").Where("job_id = ? AND event_key = ?", jobID, key).Take(&prior).Error
	if err == nil {
		if !bytes.Equal(prior.Payload, payload) {
			return ErrEventConflict
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if job.State == "done" || job.State == "failed" || job.State == "cancelled" {
		return ErrEventClosed
	}
	now := time.Now().UTC()
	if job.WaitKey == key && job.WaitUntil != nil && !now.Before(*job.WaitUntil) {
		return ErrEventLate
	}
	if err = tx.Table(t.Events).Create(&eventRow{JobID: jobID, EventKey: key, Payload: payload, ReceivedAt: now}).Error; err != nil {
		return err
	}
	if job.State == "ready" && job.WaitKey == key {
		if err = tx.Table(t.Jobs).Where("id = ?", jobID).Update("ready_at", now).Error; err != nil {
			return err
		}
		if s.EnableOutbox {
			return tx.Table(t.Outbox).Create(&outboxRow{JobID: job.ID, Kind: job.Kind, Version: job.Version, AvailableAt: now}).Error
		}
		return nil
	}
	return nil
}

func (s Store) LoadResult(ctx context.Context, jobID string, target any, decode func([]byte, any) error) error {
	if s.DB == nil || jobID == "" || target == nil || decode == nil {
		return errors.New("queue gorm: invalid result lookup")
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	var row resultRow
	if err = s.DB.WithContext(ctx).Table(t.Results).Select("payload").Where("job_id = ?", jobID).Take(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.Join(queue.ErrResultPending, err)
		}
		return err
	}
	return decode(row.Payload, target)
}

// Failed returns a bounded, stable page of terminal jobs for inspection.
// kind accepts the same exact or dotted-prefix form as Claim.
func (s Store) Failed(ctx context.Context, kind, version, afterID string, limit int) ([]queue.Job, error) {
	if s.DB == nil || kind == "" || version == "" || limit < 1 || limit > 100 {
		return nil, errors.New("queue gorm: invalid failed-job query")
	}
	t, err := s.names()
	if err != nil {
		return nil, err
	}
	kindClause, kindArg := kindPredicate(kind)
	query := s.DB.WithContext(ctx).Table(t.Jobs).
		Where("version = ? AND state = ? AND id > ?", version, "failed", afterID).
		Where(kindClause, kindArg)
	var rows []jobRow
	if err := query.Order("id").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	jobs := make([]queue.Job, len(rows))
	for i, row := range rows {
		jobs[i] = rowToJob(row)
	}
	return jobs, nil
}

// ReplayFailed resets a terminal job for a deliberate operator replay. The
// attempt count resets, replay count and fence advance, and the outbox wakeup
// is committed atomically with the state change.
func (s Store) ReplayFailed(ctx context.Context, kind, version, jobID string, readyAt time.Time) error {
	if strings.HasPrefix(jobID, "dag:") {
		return queue.ErrJobNotFailed
	}
	if s.DB == nil || kind == "" || version == "" || jobID == "" || readyAt.IsZero() {
		return errors.New("queue gorm: invalid failed-job replay")
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	if !s.EnableOutbox {
		kindClause, kindArg := kindPredicate(kind)
		result := s.DB.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true}).Table(t.Jobs).
			Where("id = ? AND version = ? AND state = ?", jobID, version, "failed").
			Where(kindClause, kindArg).Updates(map[string]any{
			"state": "ready", "ready_at": readyAt.UTC(), "attempt": 0,
			"replay_count": gorm.Expr("replay_count + 1"), "fence": gorm.Expr("fence + 1"),
			"lease_until": nil, "last_error": "", "wait_key": "", "wait_until": nil,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return queue.ErrJobNotFailed
		}
		s.Wakeup.Notify()
		return nil
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row jobRow
		kindClause, kindArg := kindPredicate(kind)
		query := tx.Table(t.Jobs).Select("id", "kind", "version", "replay_count", "fence").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND version = ? AND state = ?", jobID, version, "failed").
			Where(kindClause, kindArg)
		if err := query.Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return queue.ErrJobNotFailed
			}
			return err
		}
		result := tx.Table(t.Jobs).Where("id = ? AND state = ? AND fence = ?", jobID, "failed", row.Fence).Updates(map[string]any{
			"state": "ready", "ready_at": readyAt.UTC(), "attempt": 0, "replay_count": row.ReplayCount + 1,
			"fence": row.Fence + 1, "lease_until": nil, "last_error": "", "wait_key": "", "wait_until": nil,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return queue.ErrLeaseLost
		}
		if s.EnableOutbox {
			return tx.Table(t.Outbox).Create(&outboxRow{JobID: row.ID, Kind: row.Kind, Version: row.Version, AvailableAt: readyAt.UTC()}).Error
		}
		return nil
	})
}

func gormTx(tx queue.Transaction) (*gorm.DB, error) {
	value, ok := tx.(*gorm.DB)
	if !ok || value == nil {
		return nil, errors.New("queue gorm: transaction must be *gorm.DB")
	}
	return value, nil
}

func jobToRow(job queue.Job) *jobRow {
	return &jobRow{ID: job.ID, Kind: job.Kind, Version: job.Version, Subject: job.Subject, TraceParent: job.TraceParent, TraceState: job.TraceState, Payload: job.Payload, State: "ready", ReadyAt: job.ReadyAt, ReplayCount: job.ReplayCount, Generation: job.Generation}
}

func rowToJob(row jobRow) queue.Job {
	job := queue.Job{ID: row.ID, Kind: row.Kind, Version: row.Version, Subject: row.Subject, TraceParent: row.TraceParent, TraceState: row.TraceState, Payload: row.Payload, Attempt: row.Attempt, ReplayCount: row.ReplayCount, Generation: row.Generation, Fence: row.Fence, ReadyAt: row.ReadyAt, WaitKey: row.WaitKey}
	if row.LeaseUntil != nil {
		job.LeaseUntil = *row.LeaseUntil
	}
	if row.WaitUntil != nil {
		job.WaitUntil = *row.WaitUntil
	}
	return job
}

// CancelJobsInTransaction revokes ready/running leases in the caller's SQL
// transaction. Lock all rows before changing any, so a group cancellation
// can then acquire its join lock in the same order as child completion.
// Only the orchestration adapter should call this with verified membership.
func (s Store) CancelJobsInTransaction(transaction queue.Transaction, ids []string, reason string) ([]string, error) {
	tx, err := gormTx(transaction)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 || len(ids) > 1000 || reason == "" || len(reason) > 2048 {
		return nil, errors.New("queue gorm: invalid cancellation")
	}
	t, err := s.names()
	if err != nil {
		return nil, err
	}
	var rows []jobRow
	if err := tx.Table(t.Jobs).Select("id,state").Where("id IN ?", ids).Order("id").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) != len(ids) {
		return nil, errors.New("queue gorm: missing cancellation member")
	}
	cancelled := make([]string, 0, len(rows))
	for _, row := range rows {
		switch row.State {
		case "ready", "running":
			cancelled = append(cancelled, row.ID)
		case "done", "failed", "cancelled":
		default:
			return nil, errors.New("queue gorm: invalid cancellation state")
		}
	}
	if len(cancelled) > 0 {
		result := tx.Table(t.Jobs).Where("id IN ?", cancelled).Updates(map[string]any{"state": "cancelled", "lease_until": nil, "fence": gorm.Expr("fence + 1"), "last_error": reason, "wait_key": "", "wait_until": nil, "payload": []byte{}})
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != int64(len(cancelled)) {
			return nil, queue.ErrLeaseLost
		}
	}
	return cancelled, nil
}
