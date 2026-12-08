package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	sqlbudget "github.com/liangyt123/stepharbor/plugins/budget/sql"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/budget"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/search"
)

type submission struct {
	ID string `gorm:"primaryKey"`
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
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "demo"), Workers: 4, RecordCodec: recordcodec.RecordOptions{}})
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
	client, blobs, closeProvider, err := openDemoProvider(dir)
	if err != nil {
		return fail(err)
	}
	cleanupProvider = closeProvider
	ledger, err := sqlbudget.NewSQL(db, "research")
	if err != nil {
		return fail(err)
	}
	if err := ledger.EnsureTables(ctx); err != nil {
		return fail(err)
	}
	child, err := researchChild(ledger, client, blobs)
	if err != nil {
		return fail(err)
	}
	h, err := stepharbor.BindSearch(app, "multiround", "1", search.Limits{MaxRounds: 4, MaxPerRound: 5, MaxCandidates: 10, RoundTimeout: time.Minute}, researchStrategy(), child)
	if err != nil {
		return fail(err)
	}
	verifyPlan, err := verificationPlan(blobs)
	if err != nil {
		return fail(err)
	}
	verify, err := stepharbor.BindDAG(app, "scientific-verification", "1", dag.Limits{MaxNodes: 11, MaxParallel: 4}, verifyPlan)
	if err != nil {
		return fail(err)
	}
	if err := app.Start(ctx); err != nil {
		return fail(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /investigations", func(w http.ResponseWriter, r *http.Request) {
		var req submission
		if code, err := httpkit.DecodeJSON(w, r, 8192, &req); err != nil {
			http.Error(w, err.Error(), code)
			return
		}
		if req.ID == "" || len(req.ID) > 128 {
			http.Error(w, "invalid id", 400)
			return
		}
		// The budget identity is derived from the durable logical job identity.
		ledgerID := h.JobID(req.ID)
		if err := ledger.Create(r.Context(), ledgerID, budget.Units{Experiments: 10}); err != nil {
			http.Error(w, "budget unavailable", 500)
			return
		}
		input := investigation{Ledger: ledgerID, Deadline: time.Now().UTC().Add(2 * time.Minute)}
		err := h.Submit(r.Context(), req.ID, input, stepharbor.WithWrite(gormqueue.Write(func(tx *gorm.DB) error {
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
			if _, err := h.Status(r.Context(), req.ID); err != nil {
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
	mux.HandleFunc("GET /investigations/{id}", demoruntime.Result(h))
	// Search remains authoritative for candidate selection and experiment
	// budget. Verification is a separately addressable immutable DAG, never
	// a side effect of GET and never another experiment submission.
	mux.HandleFunc("POST /investigations/{id}/verification", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		status, err := h.Status(r.Context(), id)
		if errors.Is(err, queue.ErrJobNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "status unavailable", 500)
			return
		}
		if status.State != queue.JobDone {
			http.Error(w, "investigation not completed", 409)
			return
		}
		result, err := h.Await(r.Context(), id)
		if err != nil {
			http.Error(w, "investigation unavailable", 500)
			return
		}
		if result.Status != search.Converged {
			http.Error(w, "investigation not verified", 409)
			return
		}
		nodes, err := verificationGraph(result.Data)
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		err = verify.Submit(r.Context(), id, nodes)
		if err != nil && !errors.Is(err, dag.ErrGraphExists) {
			http.Error(w, "verification unavailable", 500)
			return
		}
		demoruntime.JSON(w, 202, map[string]string{"id": id})
	})
	mux.HandleFunc("GET /investigations/{id}/verification", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		snapshot, err := verify.Snapshot(r.Context(), id)
		if errors.Is(err, dag.ErrGraphAbsent) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "verification unavailable", 500)
			return
		}
		if !snapshot.Done() {
			demoruntime.JSON(w, 202, map[string]string{"state": "ready"})
			return
		}
		result, err := verify.Await(r.Context(), id)
		if err != nil {
			http.Error(w, "verification unavailable", 500)
			return
		}
		if final, ok := result.Values["verify"]; ok {
			demoruntime.JSON(w, 200, map[string]any{"state": "done", "result": final})
		} else {
			demoruntime.JSON(w, 200, map[string]string{"state": "failed"})
		}
	})
	return mux, closeService, nil
}
