package main

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	sqljoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
)

var errExistingMessage = errors.New("message already accepted")

type chatService struct {
	store   *chatStore
	app     *stepharbor.App
	handle  *stepharbor.Handle[fanout, stepharbor.FanOutResult[fanout]]
	closeDB func()
	members int
}

func openChat(ctx context.Context, path string, count int) (*chatService, error) {
	db, closeDB, err := demoruntime.OpenSQLite(path)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*chatService, error) {
		closeDB()
		return nil, err
	}
	if err := db.AutoMigrate(&message{}, &member{}, &delivery{}); err != nil {
		return fail(err)
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&member{}).Where("`group` = ?", "demo").Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return seed(ctx, tx, "demo", count)
		}
		if n != int64(count) {
			return fmt.Errorf("existing membership size %d differs from configured %d", n, count)
		}
		return nil
	}); err != nil {
		return fail(err)
	}
	store := &chatStore{db: db}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: sqljoin.Storage(gormqueue.Store{DB: db}, "chat"), RecordCodec: recordcodec.RecordOptions{}, Workers: 4})
	if err != nil {
		return fail(err)
	}
	handle, err := demoruntime.BindAndStart(ctx, app, func(app *stepharbor.App) (*stepharbor.Handle[fanout, stepharbor.FanOutResult[fanout]], error) {
		return bindChat(app, store)
	})
	if err != nil {
		return fail(err)
	}
	return &chatService{store: store, app: app, handle: handle, closeDB: closeDB, members: count}, nil
}

func (s *chatService) Close() {
	_ = s.app.Close()
	s.closeDB()
}

// A retry must agree with the immutable message and find the original
// durable job. A legacy message without a job is not silently accepted.
func (s *chatService) send(ctx context.Context, m message) error {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	err := s.handle.Submit(ctx, m.ID, fanout{Message: metadata(m), Members: s.members}, gormqueue.Write(func(tx *gorm.DB) error {
		created, err := acceptMessage(tx, m)
		if err != nil {
			return err
		}
		if !created {
			return errExistingMessage
		}
		return nil
	}))
	if errors.Is(err, errExistingMessage) {
		_, err = s.handle.Status(ctx, m.ID)
	}
	return err
}
