package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/httpkit"
)

type submission struct {
	ID    string `gorm:"primaryKey"`
	Draft string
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
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "demo"), Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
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
	strategy, child, err := reviewSetup()
	if err != nil {
		return fail(err)
	}
	h, err := stepharbor.BindSearch(app, "collaboration", "1", reviewLimits(), strategy, child)
	if err != nil {
		return fail(err)
	}
	if err := app.Start(ctx); err != nil {
		return fail(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reviews", func(w http.ResponseWriter, r *http.Request) {
		var req submission
		if code, err := httpkit.DecodeJSON(w, r, 8192, &req); err != nil {
			http.Error(w, err.Error(), code)
			return
		}
		if req.ID == "" || len(req.ID) > 128 {
			http.Error(w, "invalid id", 400)
			return
		}
		if strings.TrimSpace(req.Draft) == "" || len(req.Draft) > 4096 {
			http.Error(w, "invalid draft", 400)
			return
		}
		input := discussion{Draft: req.Draft}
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
	mux.HandleFunc("GET /reviews/{id}", demoruntime.Result(h))
	return mux, closeService, nil
}
