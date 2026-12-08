package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/plugins/executor/sqlledger"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/resource"
)

const gib = int64(1 << 30)

type modelConfig struct {
	ID     string `gorm:"primaryKey"`
	Memory int64
	Rate   int
}

type trainingRun struct {
	ID      string `gorm:"primaryKey"`
	ModelID string
	JobID   string `gorm:"uniqueIndex"`
}

var (
	errInvalidRun  = errors.New("invalid training request")
	errRunConflict = errors.New("conflicting training identity")
	errRunExists   = errors.New("training already accepted")
)

type trainingService struct {
	db       *gorm.DB
	app      *stepharbor.App
	handle   *stepharbor.Handle[trainingState, trainingState]
	capacity *resource.Budget
	closeDB  func()
}

func openTraining(ctx context.Context, dir string) (*trainingService, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "workflow.db"))
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*trainingService, error) {
		closeDB()
		return nil, err
	}
	if err := db.AutoMigrate(&modelConfig{}, &trainingRun{}); err != nil {
		return fail(err)
	}
	models := []modelConfig{{"a", 4 * gib, 1}, {"b", 4 * gib, 2}, {"c", 4 * gib, 3}, {"d", 4 * gib, 4}}
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&models).Error; err != nil {
		return fail(err)
	}
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		return fail(err)
	}
	capacity, err := resource.NewBudget(8 * gib)
	if err != nil {
		return fail(err)
	}
	ledger, err := sqlledger.Open(ctx, db)
	if err != nil {
		return fail(err)
	}
	remote := &durableProvider{ledger: ledger}
	p, err := plan(remote, blobs)
	if err != nil {
		return fail(err)
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "training"), Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		return fail(err)
	}
	handle, err := stepharbor.Bind(app, p)
	if err != nil {
		_ = app.Close()
		return fail(err)
	}
	deliver := func(ctx context.Context, req request) error {
		var run trainingRun
		if err := db.WithContext(ctx).First(&run, "job_id = ?", req.Job).Error; err != nil {
			return err
		}
		if run.ModelID != req.Config.ID || handle.JobID(run.ID) != req.Job {
			return errors.New("unexpected training callback identity")
		}
		return handle.Signal(ctx, run.ID, req.Key, []byte("ready"))
	}
	if err := app.Use("executor", stepharbor.WithDrain(stepharbor.DrainDependency, ledger.Component(simulatorConfig(blobs, capacity, deliver, func(err error) { log.Print(err) })))); err != nil {
		_ = app.Abort()
		return fail(err)
	}
	if err := app.Start(ctx); err != nil {
		_ = app.Abort()
		return fail(err)
	}
	return &trainingService{db: db, app: app, handle: handle, capacity: capacity, closeDB: closeDB}, nil
}

func (s *trainingService) Close() {
	_ = s.app.Close()
	s.closeDB()
}

func (s *trainingService) submit(ctx context.Context, id, model string) error {
	if !executor.ValidID(id) || !executor.ValidID(model) {
		return errInvalidRun
	}
	var cfg modelConfig
	if err := s.db.WithContext(ctx).First(&cfg, "id = ?", model).Error; err != nil {
		return err
	}
	if cfg.Memory <= 0 || cfg.Memory > 8*gib {
		return errInvalidRun
	}
	row := trainingRun{ID: id, ModelID: model, JobID: s.handle.JobID(id)}
	input := trainingState{Config: config(cfg), Deadline: time.Now().UTC().Add(time.Minute)}
	err := s.handle.Submit(ctx, id, input, stepharbor.WithWrite(gormqueue.Write(func(tx *gorm.DB) error {
		var old trainingRun
		err := tx.First(&old, "id = ?", id).Error
		if err == nil {
			if old != row {
				return errRunConflict
			}
			return errRunExists
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(&row).Error
	})))
	if errors.Is(err, errRunExists) {
		_, err = s.handle.Status(ctx, id)
	}
	return err
}
