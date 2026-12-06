package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"stepharbor"
	"stepharbor/examples/internal/demoruntime"
	"stepharbor/plugins/artifact"
	"stepharbor/plugins/executor"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/search"
)

type suiteRow struct {
	ID     string `gorm:"primaryKey"`
	Stages string
}

type runRequest struct {
	ID       string `gorm:"primaryKey"`
	Suite    string
	Revision string
}

var (
	errInvalidRun  = errors.New("invalid pipeline request")
	errRunConflict = errors.New("conflicting pipeline identity")
	errRunExists   = errors.New("pipeline already accepted")
)

type testingService struct {
	db          *gorm.DB
	app         *stepharbor.App
	handle      *stepharbor.Handle[Pipeline, search.State[Pipeline, MatrixCase]]
	closeDB     func()
	closeRunner func()
}

func openTesting(ctx context.Context, dir string) (*testingService, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "workflow.db"))
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*testingService, error) {
		closeDB()
		return nil, err
	}
	if err := db.AutoMigrate(&suiteRow{}, &runRequest{}); err != nil {
		return fail(err)
	}
	// Seed only reusable suite definitions, never a run or deadline.
	for _, item := range []struct {
		id                            string
		regression, outage, transient bool
	}{
		{"standard", false, false, false},
		{"transient", false, false, true},
		{"regression", true, false, false},
		{"outage", false, true, false},
	} {
		raw, err := json.Marshal(demoPipeline(item.regression, item.outage, item.transient).Stages)
		if err != nil {
			return fail(err)
		}
		if err := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&suiteRow{ID: item.id, Stages: string(raw)}).Error; err != nil {
			return fail(err)
		}
	}
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		return fail(err)
	}
	remote := &matrixRunner{records: map[string]testExecution{}, blobs: blobs}
	url, closeRunner, err := demoruntime.ServeLoopback(remote)
	if err != nil {
		return fail(err)
	}
	failRunner := func(err error) (*testingService, error) {
		closeRunner()
		return fail(err)
	}
	client, err := executor.NewHTTP(url, "", 5*time.Second, 1<<20)
	if err != nil {
		return failRunner(err)
	}
	child, err := MatrixChild(client, blobs)
	if err != nil {
		return failRunner(err)
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQL(gormqueue.Store{DB: db}, "autotest"), Workers: 4})
	if err != nil {
		return failRunner(err)
	}
	// One stable version accepts all validated suites (up to eight stages).
	limits := search.Limits{MaxRounds: 16, MaxPerRound: 64, MaxCandidates: 1024, RoundTimeout: 15 * time.Second}
	handle, err := stepharbor.BindSearch(app, "test-pipeline", "1", limits, MatrixStrategy(), child)
	if err == nil {
		err = app.Start(ctx)
	}
	if err != nil {
		_ = app.Close()
		return failRunner(err)
	}
	return &testingService{db: db, app: app, handle: handle, closeDB: closeDB, closeRunner: closeRunner}, nil
}

func (s *testingService) Close() {
	_ = s.app.Close()
	s.closeRunner()
	s.closeDB()
}

func (s *testingService) submit(ctx context.Context, req runRequest) error {
	if !executor.ValidID(req.ID) || req.Revision == "" || len(req.Revision) > 128 || !executor.ValidID(req.Suite) {
		return errInvalidRun
	}
	var suite suiteRow
	if err := s.db.WithContext(ctx).First(&suite, "id = ?", req.Suite).Error; err != nil {
		return err
	}
	p := Pipeline{Revision: req.Revision, Deadline: time.Now().UTC().Add(45 * time.Second)}
	if err := json.Unmarshal([]byte(suite.Stages), &p.Stages); err != nil {
		return err
	}
	if err := validatePipeline(p); err != nil {
		return err
	}
	err := s.handle.SubmitSQL(ctx, req.ID, p, func(tx *gorm.DB) error {
		var old runRequest
		err := tx.First(&old, "id = ?", req.ID).Error
		if err == nil {
			if old != req {
				return errRunConflict
			}
			return errRunExists
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(&req).Error
	})
	if errors.Is(err, errRunExists) {
		_, err = s.handle.Status(ctx, req.ID)
	}
	return err
}
