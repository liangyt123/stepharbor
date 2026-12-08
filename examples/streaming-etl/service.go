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

type inputRow struct {
	ID  string `gorm:"primaryKey"`
	Raw string
}

var errDuplicate = errors.New("duplicate record")
var errConflict = errors.New("conflicting record")

func openService(ctx context.Context, dir string) (http.Handler, func(), error) {
	db, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "workflow.db"))
	if err != nil {
		return nil, nil, err
	}
	if err := db.AutoMigrate(&inputRow{}); err != nil {
		closeDB()
		return nil, nil, err
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "demo"), Workers: 8, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	closeService := func() {
		_ = app.Close()
		closeDB()
	}
	h, _, metrics, err := bindETL(app)
	if err != nil {
		closeService()
		return nil, nil, err
	}
	if err := app.Start(ctx); err != nil {
		closeService()
		return nil, nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /records", func(w http.ResponseWriter, r *http.Request) {
		var req inputRow
		if code, err := httpkit.DecodeJSON(w, r, 8192, &req); err != nil {
			http.Error(w, err.Error(), code)
			return
		}
		if strings.TrimSpace(req.ID) == "" || len(req.ID) > 128 || len(req.Raw) > 4096 {
			http.Error(w, "invalid record", 400)
			return
		}
		err := h.Submit(r.Context(), req.ID, record{Raw: req.Raw}, stepharbor.WithWrite(gormqueue.Write(func(tx *gorm.DB) error {
			var old inputRow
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
	mux.HandleFunc("GET /records/{id}", demoruntime.Result(h))
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		demoruntime.JSON(w, 200, map[string]int64{"items": metrics.Items.Load(), "batches": metrics.Batches.Load()})
	})
	return mux, closeService, nil
}
