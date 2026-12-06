// Package sqlledger provides a durable execution record and completion
// outbox for a service-owned executor. It does not execute work or decide
// whether an interrupted external operation is safe to repeat.
package sqlledger

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"stepharbor/plugins/executor"
)

type row struct {
	ID       string `gorm:"primaryKey;size:128"`
	Spec     string
	Status   string
	State    string `gorm:"index"`
	Notified bool   `gorm:"index"`
}

func (row) TableName() string { return "executor_ledger" }

type Ledger struct{ db *gorm.DB }

type Record struct {
	Spec     executor.Spec
	Status   executor.Status
	Notified bool
}

func Open(ctx context.Context, db *gorm.DB) (*Ledger, error) {
	if db == nil {
		return nil, executor.ErrInvalid
	}
	if err := db.WithContext(ctx).AutoMigrate(&row{}); err != nil {
		return nil, err
	}
	return &Ledger{db: db}, nil
}

func decode(r row) (Record, error) {
	var out Record
	if err := json.Unmarshal([]byte(r.Spec), &out.Spec); err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(r.Status), &out.Status); err != nil {
		return out, err
	}
	out.Notified = r.Notified
	if out.Spec.ID != r.ID || out.Spec.Validate() != nil || out.Status.Validate(r.ID) != nil || string(out.Status.State) != r.State {
		return out, executor.ErrInvalid
	}
	return out, nil
}

// Submit persists the exact specification before work is admitted. The
// database primary key arbitrates concurrent duplicates.
func (l *Ledger) Submit(ctx context.Context, spec executor.Spec) (executor.Status, error) {
	if err := spec.Validate(); err != nil {
		return executor.Status{}, err
	}
	spec.Deadline = spec.Deadline.UTC()
	if len(spec.Input) == 0 {
		spec.Input = nil
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return executor.Status{}, err
	}
	status := executor.Status{ID: spec.ID, State: executor.Queued}
	st, err := json.Marshal(status)
	if err != nil {
		return executor.Status{}, err
	}
	err = l.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row{ID: spec.ID, Spec: string(raw), Status: string(st), State: string(status.State)}).Error
	if err != nil {
		return executor.Status{}, err
	}
	old, err := l.Read(ctx, spec.ID)
	if err != nil {
		return executor.Status{}, err
	}
	if !reflect.DeepEqual(old.Spec, spec) {
		return executor.Status{}, executor.ErrConflict
	}
	return old.Status, nil
}

func (l *Ledger) Read(ctx context.Context, id string) (Record, error) {
	if !executor.ValidID(id) {
		return Record{}, executor.ErrInvalid
	}
	var r row
	err := l.db.WithContext(ctx).First(&r, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Record{}, executor.ErrMissing
	}
	if err != nil {
		return Record{}, err
	}
	return decode(r)
}

func (l *Ledger) Inspect(ctx context.Context, id string) (executor.Status, error) {
	r, err := l.Read(ctx, id)
	return r.Status, err
}

// Pending returns bounded queued records. It is a scheduling hint, not an
// exclusive claim. This adapter is used by a single service process.
func (l *Ledger) Pending(ctx context.Context, limit int) ([]Record, error) {
	return l.list(ctx, "state = ?", []any{string(executor.Queued)}, limit)
}

// Undelivered returns immutable terminal records requiring notification.
func (l *Ledger) Undelivered(ctx context.Context, limit int) ([]Record, error) {
	return l.list(ctx, "state IN ? AND notified = ?", []any{[]string{string(executor.Succeeded), string(executor.Failed), string(executor.Cancelled)}, false}, limit)
}

func (l *Ledger) list(ctx context.Context, where string, args []any, limit int) ([]Record, error) {
	if limit < 1 || limit > 1000 {
		return nil, executor.ErrInvalid
	}
	var rows []row
	if err := l.db.WithContext(ctx).Where(where, args...).Order("id").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(rows))
	for _, r := range rows {
		v, err := decode(r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Finish commits terminal status and notification intent in the same row.
// Duplicate identical completion is harmless; terminal status is immutable.
// The caller must establish actual terminal execution before calling Finish.
func (l *Ledger) Finish(ctx context.Context, status executor.Status) error {
	if status.Validate(status.ID) != nil || !status.State.Terminal() {
		return executor.ErrInvalid
	}
	raw, err := json.Marshal(status)
	if err != nil {
		return err
	}
	res := l.db.WithContext(ctx).Model(&row{}).Where("id = ? AND state IN ?", status.ID, []string{string(executor.Queued), string(executor.Running)}).
		Updates(map[string]any{"status": string(raw), "state": string(status.State), "notified": false})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 1 {
		return nil
	}
	old, err := l.Read(ctx, status.ID)
	if err != nil {
		return err
	}
	prior, err := json.Marshal(old.Status)
	if err != nil {
		return err
	}
	if string(prior) != string(raw) {
		return executor.ErrConflict
	}
	return nil
}

// AckNotification is called only after the recipient durably acknowledges
// delivery. A crash before Ack causes at-least-once notification.
func (l *Ledger) AckNotification(ctx context.Context, id string) error {
	if !executor.ValidID(id) {
		return executor.ErrInvalid
	}
	res := l.db.WithContext(ctx).Model(&row{}).Where("id = ? AND state IN ?", id, []string{string(executor.Succeeded), string(executor.Failed), string(executor.Cancelled)}).
		Update("notified", true)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		old, err := l.Read(ctx, id)
		if err != nil {
			return err
		}
		if !old.Status.State.Terminal() || !old.Notified {
			return executor.ErrConflict
		}
	}
	return nil
}
