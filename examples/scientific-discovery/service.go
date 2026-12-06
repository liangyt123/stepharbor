package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"stepharbor"
	"stepharbor/examples/internal/demoruntime"
	"stepharbor/src/budget"
	"stepharbor/src/httpkit"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/search"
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
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQL(gormqueue.Store{DB: db}, "demo"), Workers: 4})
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
	ledger, err := budget.NewSQL(db, "research")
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
		err := h.SubmitSQL(r.Context(), req.ID, input, func(tx *gorm.DB) error {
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
		})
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
	return mux, closeService, nil
}
