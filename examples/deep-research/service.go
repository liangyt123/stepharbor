package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/httpkit"
)

type submission struct {
	ID    string `gorm:"primaryKey"`
	Depth int
}

var errDuplicate = errors.New("duplicate request")
var errConflict = errors.New("conflicting request")

func openService(ctx context.Context, dir string) (http.Handler, func(), error) {
	db, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "workflow.db"))
	if err != nil {
		return nil, nil, err
	}
	if err := db.AutoMigrate(&submission{}); err != nil {
		closeDB()
		return nil, nil, err
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "demo"), Workers: 1, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	cleanupProvider := func() {}
	closeService := func() {
		_ = app.Close()
		cleanupProvider()
		closeDB()
	}
	fail := func(err error) (http.Handler, func(), error) {
		closeService()
		return nil, nil, err
	}
	child, err := researchGraphPlan()
	if err != nil {
		return fail(err)
	}
	h, err := stepharbor.BindDAG(app, "research-graph", "1", dag.Limits{MaxNodes: 8, MaxParallel: 4}, child)
	if err != nil {
		return fail(err)
	}
	if err := app.Start(ctx); err != nil {
		return fail(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /researches", func(w http.ResponseWriter, r *http.Request) {
		var req submission
		if code, err := httpkit.DecodeJSON(w, r, 8192, &req); err != nil {
			http.Error(w, err.Error(), code)
			return
		}
		if req.ID == "" || len(req.ID) > 128 {
			http.Error(w, "invalid id", 400)
			return
		}
		if req.Depth < 0 || req.Depth > 2 {
			http.Error(w, "depth must be between zero and two", 400)
			return
		}
		err := h.Submit(r.Context(), req.ID, researchGraph(req.Depth), stepharbor.WithWrite(gormqueue.Write(func(tx *gorm.DB) error {
			var old submission
			err := tx.First(&old, "id = ?", req.ID).Error
			if err == nil {
				if old != req {
					return errConflict
				}
				return errDuplicate
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			return tx.Create(&req).Error
		})))
		switch {
		case err == nil:
			demoruntime.JSON(w, 202, map[string]string{"id": req.ID})
		case errors.Is(err, errDuplicate):
			if _, err := h.Snapshot(r.Context(), req.ID); err != nil {
				http.Error(w, "status unavailable", 500)
				return
			}
			demoruntime.JSON(w, 202, map[string]string{"id": req.ID})
		case errors.Is(err, errConflict):
			http.Error(w, err.Error(), 409)
		default:
			http.Error(w, "submission failed", 500)
		}
	})
	mux.HandleFunc("GET /researches/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		snapshot, err := h.Snapshot(r.Context(), id)
		if errors.Is(err, dag.ErrGraphAbsent) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "status unavailable", 500)
			return
		}
		if !snapshot.Done() {
			demoruntime.JSON(w, 202, map[string]string{"state": "ready"})
			return
		}
		result, err := h.Await(r.Context(), id)
		if err != nil {
			http.Error(w, "result unavailable", 500)
			return
		}
		if root, ok := result.Values["q"]; ok {
			demoruntime.JSON(w, 200, map[string]any{"state": "done", "result": root})
		} else {
			demoruntime.JSON(w, 200, map[string]string{"state": "failed"})
		}
	})
	return mux, closeService, nil
}
