// Package main wires the Postmatch v2 demo application.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	ginadapter "github.com/liangyt123/stepharbor/plugins/http/gin"
	metrics "github.com/liangyt123/stepharbor/plugins/observability/prometheus"
	recoveryhttp "github.com/liangyt123/stepharbor/plugins/recovery/http"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type post struct {
	ID             string `gorm:"primaryKey;size:64"`
	OwnerID        string `gorm:"size:64;uniqueIndex:posts_owner_idem,priority:1"`
	IdempotencyKey string `gorm:"size:128;uniqueIndex:posts_owner_idem,priority:2"`
	Status         string `gorm:"size:24;index"`
	CreatedAt      time.Time
}

type interaction struct {
	ID        uint64 `gorm:"primaryKey;autoIncrement"`
	PostID    string `gorm:"size:64;index;uniqueIndex:interaction_dedupe,priority:1"`
	PersonaID string `gorm:"size:64;uniqueIndex:interaction_dedupe,priority:2"`
	Action    string `gorm:"size:16"`
	Comment   string `gorm:"size:1024"`
}

type postRequest struct {
	Text  string   `json:"text"`
	Media []string `json:"media,omitempty"`
}

func reviewStarter(client *httpkit.JSONClient, callbackURL, callbackToken string) func(context.Context, workflow.StepContext, state, string) error {
	return func(ctx context.Context, step workflow.StepContext, s state, key string) error {
		return client.CallJSON(ctx, "/moderate/start", reviewStart{JobID: step.JobID, EventKey: key, State: s, CallbackURL: callbackURL, CallbackToken: callbackToken}, nil)
	}
}

func newRouter(db *gorm.DB, store gormqueue.Store, plan *workflow.Plan[state, result], app *engine.Engine, stage map[string]*metrics.Duration) *gin.Engine {
	r := ginadapter.NewGinRouter()
	adminToken := env("ADMIN_TOKEN", "demo-admin")
	callbackToken := env("CALLBACK_TOKEN", "demo-callback-token")
	r.POST("/internal/moderation/callback", gin.WrapH(httpkit.EventHandler(store, store, func(r *http.Request) bool { return r.Header.Get("X-Callback-Token") == callbackToken })))
	r.POST("/v1/posts", func(c *gin.Context) {
		owner, ok := ginadapter.BearerOwner(c, 64)
		if !ok {
			ginadapter.WriteError(c, 401, "bearer token required")
			return
		}
		key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
		if key == "" || len(key) > 128 {
			ginadapter.WriteError(c, 400, "bearer owner and Idempotency-Key are required")
			return
		}
		var req postRequest
		if status, err := httpkit.DecodeJSON(c.Writer, c.Request, 1<<20, &req); err != nil {
			ginadapter.WriteError(c, status, err.Error())
			return
		}
		if strings.TrimSpace(req.Text) == "" && len(req.Media) == 0 {
			ginadapter.WriteError(c, 400, "post requires text or media")
			return
		}
		if len(req.Media) > 16 || len(req.Text) > 20000 {
			ginadapter.WriteError(c, 413, "post exceeds limits")
			return
		}
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(owner+"\x00"+key)))[:32]
		// Most idempotency retries arrive after the first transaction
		// commits. Avoid a failed INSERT and rollback for those requests.
		var prior post
		lookup := db.WithContext(c.Request.Context()).Where("id = ? AND owner_id = ? AND idempotency_key = ?", id, owner, key).Take(&prior).Error
		if lookup == nil {
			c.JSON(202, gin.H{"id": prior.ID, "status": prior.Status})
			return
		}
		if !errors.Is(lookup, gorm.ErrRecordNotFound) {
			ginadapter.WriteError(c, 500, "post could not be accepted")
			return
		}
		p := post{ID: id, OwnerID: owner, IdempotencyKey: key, Status: "queued", CreatedAt: time.Now().UTC()}
		s := state{PostID: id, OwnerID: owner, Text: req.Text, Media: req.Media}
		err := db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&p).Error; err != nil {
				return err
			}
			return plan.Enqueue(c.Request.Context(), store, tx, id, owner, s, time.Now().UTC())
		})
		if err != nil {
			var existing post
			if db.WithContext(c.Request.Context()).Where("owner_id = ? AND idempotency_key = ?", owner, key).Take(&existing).Error == nil {
				c.JSON(202, gin.H{"id": existing.ID, "status": existing.Status})
				return
			}
			ginadapter.WriteError(c, 500, "post could not be accepted")
			return
		}
		c.JSON(202, gin.H{"id": id, "status": "queued"})
	})
	r.GET("/v1/posts/:id", func(c *gin.Context) {
		owner, ok := ginadapter.BearerOwner(c, 64)
		if !ok {
			ginadapter.WriteError(c, 401, "bearer token required")
			return
		}
		var p post
		if err := db.WithContext(c.Request.Context()).Where("owner_id = ?", owner).First(&p, "id = ?", c.Param("id")).Error; err != nil {
			ginadapter.WriteError(c, 404, "post not found")
			return
		}
		reply := gin.H{"id": p.ID, "status": p.Status, "created_at": p.CreatedAt}
		if p.Status == "completed" || p.Status == "rejected" {
			var out result
			if err := store.LoadResult(c.Request.Context(), p.ID, &out, recordcodec.UnmarshalRecord); err == nil {
				reply["result"] = out
			}
		}
		c.JSON(200, reply)
	})
	manager := recovery.Manager{Store: store, Kind: "postmatch.*", Version: "v1"}
	r.Any("/admin/*path", gin.WrapH(recoveryhttp.HTTPHandler(manager, func(r *http.Request) bool { return r.Header.Get("X-Admin-Token") == adminToken })))
	r.GET("/workflow", func(c *gin.Context) { c.Data(200, "text/html; charset=utf-8", plan.MermaidHTML()) })
	r.GET("/metrics", func(c *gin.Context) {
		c.Header("Content-Type", "text/plain; version=0.0.4")
		for name, m := range stage {
			metrics.WriteDuration(c.Writer, "postmatch", name, m)
		}
		metrics.WriteResources(c.Writer, "postmatch", app.Resources().Stats())
	})
	return r
}
