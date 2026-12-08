package main

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	sqljoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
)

type participant struct {
	ID string `gorm:"primaryKey"`
}

type activity struct {
	ID string `gorm:"primaryKey"`
}

type progress struct {
	ID               string `gorm:"primaryKey"`
	Activity         string
	Participant      string
	CompletedActions int
}

var (
	errInvalidProgress  = errors.New("invalid progress")
	errProgressConflict = errors.New("conflicting progress identity")
	errExistingProgress = errors.New("progress already accepted")
)

type activityService struct {
	db      *gorm.DB
	app     *stepharbor.App
	handle  *stepharbor.Handle[task, string]
	closeDB func()
}

func openActivity(ctx context.Context, path string) (*activityService, error) {
	db, closeDB, err := demoruntime.OpenSQLite(path)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*activityService, error) {
		closeDB()
		return nil, err
	}
	if err := db.AutoMigrate(&participant{}, &activity{}, &progress{}, &award{}); err != nil {
		return fail(err)
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&activity{ID: "launch-week"}).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&[]participant{{ID: "lin"}, {ID: "sam"}}).Error
	}); err != nil {
		return fail(err)
	}
	plan, err := buildPlan()
	if err != nil {
		return fail(err)
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: sqljoin.Storage(gormqueue.Store{DB: db}, "activity"), RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		return fail(err)
	}
	handle, err := demoruntime.BindAndStart(ctx, app, func(app *stepharbor.App) (*stepharbor.Handle[task, string], error) {
		return stepharbor.Bind(app, plan)
	})
	if err != nil {
		return fail(err)
	}
	return &activityService{db: db, app: app, handle: handle, closeDB: closeDB}, nil
}

func (s *activityService) Close() {
	_ = s.app.Close()
	s.closeDB()
}

func (s *activityService) submit(ctx context.Context, p progress) error {
	if p.ID == "" || len(p.ID) > 128 || p.Activity == "" || p.Participant == "" || p.CompletedActions < 0 {
		return errInvalidProgress
	}
	input := task{Activity: p.Activity, Participant: p.Participant, CompletedActions: p.CompletedActions}
	err := s.handle.Submit(ctx, p.ID, input, gormqueue.Write(func(tx *gorm.DB) error {
		var old progress
		err := tx.First(&old, "id = ?", p.ID).Error
		if err == nil {
			if old != p {
				return errProgressConflict
			}
			return errExistingProgress
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var a activity
		if err := tx.First(&a, "id = ?", p.Activity).Error; err != nil {
			return err
		}
		var who participant
		if err := tx.First(&who, "id = ?", p.Participant).Error; err != nil {
			return err
		}
		return tx.Create(&p).Error
	}))
	if errors.Is(err, errExistingProgress) {
		_, err = s.handle.Status(ctx, p.ID)
	}
	return err
}
