package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/matching"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/workflow"
)

const (
	reserved = "reserved"
	active   = "active"
	expired  = "expired"
	canceled = "canceled"
	closed   = "closed"
	joinKey  = "both-joined"
)

var (
	errUnavailable = errors.New("room or partner unavailable")
	errWrongUser   = errors.New("speaker is not part of the session")
	errConflict    = errors.New("request conflicts with the session state")
)

type room struct {
	ID         string `gorm:"primaryKey" json:"id"`
	Name       string `json:"name"`
	Language   string `json:"language"`
	Capacity   int    `json:"capacity"`
	Used       int    `json:"used"`
	LatencyMS  int    `json:"latency_ms"`
	Popularity int    `json:"popularity"`
}

type speaker struct {
	ID           string `gorm:"primaryKey"`
	Language     string
	Wants        string
	Blocked      string
	WaitingSince time.Time
	SessionID    string `gorm:"not null;default:'';index"`
}

type session struct {
	ID          string    `gorm:"primaryKey" json:"id"`
	RoomID      string    `json:"room"`
	Requester   string    `json:"requester"`
	Partner     string    `json:"partner"`
	JoinedFirst bool      `json:"requester_joined"`
	JoinedPeer  bool      `json:"partner_joined"`
	CancelAsked bool      `json:"cancel_requested"`
	Deadline    time.Time `json:"join_deadline"`
	Status      string    `json:"status"`
}

type award struct {
	SessionID string `gorm:"primaryKey"`
	SpeakerID string `gorm:"primaryKey"`
	Points    int
}

type joinState struct {
	SessionID string
	Deadline  time.Time
	Status    string
}

type startRequest struct {
	ID      string `json:"id"`
	Room    string `json:"room"`
	Speaker string `json:"speaker"`
}

func (a *application) setup(ctx context.Context) error {
	if err := a.db.WithContext(ctx).AutoMigrate(&room{}, &speaker{}, &session{}, &award{}); err != nil {
		return err
	}
	if err := a.store.EnsureTables(ctx); err != nil {
		return err
	}
	now := time.Now().UTC()
	rooms := []room{
		{ID: "quiet", Name: "Language Cafe", Language: "en", Capacity: 2, LatencyMS: 15, Popularity: 70},
		{ID: "lounge", Name: "English Lounge", Language: "en", Capacity: 4, LatencyMS: 90, Popularity: 100},
		{ID: "mandarin", Name: "Mandarin Club", Language: "zh", Capacity: 4, LatencyMS: 20, Popularity: 75},
	}
	speakers := []speaker{
		{ID: "lin", Language: "zh", Wants: "en", Blocked: "alex", WaitingSince: now},
		{ID: "mei", Language: "zh", Wants: "en", WaitingSince: now.Add(-time.Second)},
		{ID: "alex", Language: "en", Wants: "zh", WaitingSince: now.Add(-time.Minute)},
		{ID: "riley", Language: "en", Wants: "zh", WaitingSince: now.Add(-40 * time.Second)},
		{ID: "sam", Language: "en", Wants: "zh", WaitingSince: now.Add(-30 * time.Second)},
	}
	if err := a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rooms).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&speakers).Error
	}); err != nil {
		return err
	}
	plan, err := workflow.Build(workflow.Spec[joinState, string]{Codec: recordcodec.RecordOptions{}, Name: "voice-room", Version: "1", Start: "wait-for-join",
		Steps: map[string]workflow.Step[joinState]{
			"wait-for-join": {Run: func(_ context.Context, step workflow.StepContext, s joinState) (workflow.Outcome[joinState], error) {
				switch {
				case step.HasEvent && string(step.Event) == canceled:
					s.Status = canceled
					return workflow.Complete(s, workflow.EffectOption(func(transaction queue.Transaction) error {
						return finishSession(transaction.(*gorm.DB), s.SessionID, reserved, canceled)
					})), nil
				case step.HasEvent && string(step.Event) == "joined":
					s.Status = active
					return workflow.Complete(s, workflow.EffectOption(func(transaction queue.Transaction) error {
						tx := transaction.(*gorm.DB)
						update := tx.Model(&session{}).
							Where("id = ? AND status = ? AND joined_first = ? AND joined_peer = ?", s.SessionID, reserved, true, true).
							Update("status", active)
						return requireUpdate(update)
					})), nil
				case step.HasEvent:
					return workflow.Outcome[joinState]{}, errors.New("unexpected room event")
				case step.TimedOut:
					s.Status = expired
					return workflow.Complete(s, workflow.EffectOption(func(transaction queue.Transaction) error {
						return finishSession(transaction.(*gorm.DB), s.SessionID, reserved, expired)
					})), nil
				default:
					return workflow.Wait(s, joinKey, s.Deadline), nil
				}
			}},
		},
		Result: func(s joinState) string { return s.Status },
	})
	a.plan = plan
	return err
}

func partnerFor(ctx context.Context, requester speaker, candidates []speaker) (speaker, error) {
	m := matching.New(
		func(context.Context, speaker) ([]speaker, error) { return candidates, nil },
		func(person speaker, candidates []speaker) []speaker {
			return rank.Select(nil, candidates, 1, func(candidate speaker) (speaker, bool) {
				return candidate, candidate.ID != person.ID && candidate.Language == person.Wants &&
					candidate.Wants == person.Language && person.Blocked != candidate.ID && candidate.Blocked != person.ID
			}, func(a, b speaker) bool {
				if a.WaitingSince.Equal(b.WaitingSince) {
					return a.ID < b.ID
				}
				return a.WaitingSince.Before(b.WaitingSince)
			})
		}, nil,
	)
	matches, err := m.Match(ctx, requester)
	if err != nil {
		return speaker{}, err
	}
	if len(matches) == 0 {
		return speaker{}, errUnavailable
	}
	return matches[0], nil
}

func (a *application) start(ctx context.Context, req startRequest) (session, error) {
	var matched session
	err := a.store.Transact(ctx, func(transaction queue.Transaction) error {
		tx := transaction.(*gorm.DB)
		switch err := tx.First(&matched, "id = ?", req.ID).Error; {
		case err == nil:
			if matched.RoomID != req.Room || matched.Requester != req.Speaker {
				return errConflict
			}
			return nil
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		}

		var requester speaker
		if err := tx.First(&requester, "id = ?", req.Speaker).Error; err != nil {
			return err
		}
		if requester.SessionID != "" {
			return errUnavailable
		}
		var waiting []speaker
		if err := tx.Where("session_id = '' AND language = ? AND wants = ?", requester.Wants, requester.Language).Find(&waiting).Error; err != nil {
			return err
		}
		partner, err := partnerFor(ctx, requester, waiting)
		if err != nil {
			return err
		}
		if err := requireUpdate(tx.Model(&room{}).
			Where("id = ? AND language = ? AND used + 2 <= capacity", req.Room, requester.Wants).
			UpdateColumn("used", gorm.Expr("used + 2"))); err != nil {
			return err
		}
		chosen := tx.Model(&speaker{}).
			Where("id IN ? AND session_id = ''", []string{requester.ID, partner.ID}).
			Update("session_id", req.ID)
		if chosen.Error != nil {
			return chosen.Error
		}
		if chosen.RowsAffected != 2 {
			return errUnavailable
		}
		now := time.Now().UTC()
		matched = session{ID: req.ID, RoomID: req.Room, Requester: requester.ID, Partner: partner.ID,
			Deadline: now.Add(a.joinTimeout), Status: reserved}
		if err := tx.Create(&matched).Error; err != nil {
			return err
		}
		return a.plan.Enqueue(ctx, a.store, tx, req.ID, requester.ID,
			joinState{SessionID: req.ID, Deadline: matched.Deadline}, now)
	})
	return matched, err
}

func (a *application) join(ctx context.Context, id, actor string) error {
	return a.store.Transact(ctx, func(transaction queue.Transaction) error {
		tx := transaction.(*gorm.DB)
		// Match Store.Apply's lock order: workflow row first, session second.
		// This serializes callbacks against the timeout/completion transaction.
		var locked struct{ ID string }
		if err := tx.Table("workflow_jobs").Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).Take(&locked).Error; err != nil {
			return err
		}
		var s session
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&s, "id = ?", id).Error; err != nil {
			return err
		}
		if actor != s.Requester && actor != s.Partner {
			return errWrongUser
		}
		if s.Status == active {
			return nil
		}
		if s.Status != reserved || s.CancelAsked || !time.Now().Before(s.Deadline) {
			return errConflict
		}
		field := "joined_peer"
		if actor == s.Requester {
			field = "joined_first"
			s.JoinedFirst = true
		} else {
			s.JoinedPeer = true
		}
		if err := tx.Model(&s).Update(field, true).Error; err != nil {
			return err
		}
		if s.JoinedFirst && s.JoinedPeer {
			return a.postJoinEvent(ctx, tx, s, "joined")
		}
		return nil
	})
}

func (a *application) cancel(ctx context.Context, id, actor string) error {
	return a.store.Transact(ctx, func(transaction queue.Transaction) error {
		tx := transaction.(*gorm.DB)
		// Match Store.Apply's lock order: workflow row first, session second.
		// This serializes callbacks against the timeout/completion transaction.
		var locked struct{ ID string }
		if err := tx.Table("workflow_jobs").Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).Take(&locked).Error; err != nil {
			return err
		}
		var s session
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&s, "id = ?", id).Error; err != nil {
			return err
		}
		if actor != s.Requester && actor != s.Partner {
			return errWrongUser
		}
		if s.Status == canceled || (s.Status == reserved && s.CancelAsked) {
			return nil
		}
		if s.Status != reserved || (s.JoinedFirst && s.JoinedPeer) || !time.Now().Before(s.Deadline) {
			return errConflict
		}
		if err := tx.Model(&s).Update("cancel_asked", true).Error; err != nil {
			return err
		}
		return a.postJoinEvent(ctx, tx, s, canceled)
	})
}

func (a *application) postJoinEvent(ctx context.Context, tx *gorm.DB, s session, outcome string) error {
	if err := a.store.EmitEvent(ctx, tx, s.ID, joinKey, []byte(outcome)); err != nil {
		return err
	}
	// The API deadline applies even before the worker writes its wait checkpoint.
	if !time.Now().Before(s.Deadline) {
		return errConflict
	}
	return nil
}

func (a *application) leave(ctx context.Context, id, actor string) error {
	return a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var s session
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&s, "id = ?", id).Error; err != nil {
			return err
		}
		if actor != s.Requester && actor != s.Partner {
			return errWrongUser
		}
		if s.Status == closed {
			return nil
		}
		if err := finishSession(tx, id, active, closed); err != nil {
			return err
		}
		points := []award{{id, s.Requester, 10}, {id, s.Partner, 10}}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&points).Error
	})
}

func finishSession(tx *gorm.DB, id, from, to string) error {
	var s session
	if err := tx.First(&s, "id = ?", id).Error; err != nil {
		return err
	}
	if s.Status != from {
		return errConflict
	}
	if err := requireUpdate(tx.Model(&s).Where("status = ?", from).Update("status", to)); err != nil {
		return err
	}
	if err := requireUpdate(tx.Model(&room{}).Where("id = ? AND used >= 2", s.RoomID).
		UpdateColumn("used", gorm.Expr("used - 2"))); err != nil {
		return fmt.Errorf("release seats: %w", err)
	}
	released := tx.Model(&speaker{}).Where("session_id = ?", id).
		Updates(map[string]any{"session_id": "", "waiting_since": time.Now().UTC()})
	if released.Error != nil {
		return released.Error
	}
	if released.RowsAffected != 2 {
		return fmt.Errorf("session %s: released %d speakers, want two", id, released.RowsAffected)
	}
	return nil
}

func requireUpdate(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errUnavailable
	}
	return nil
}
