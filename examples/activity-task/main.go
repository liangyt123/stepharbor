// Activity tasks award points once when a participant meets an activity goal.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/worker"
	"stepharbor/src/workflow"
)

type task struct {
	Activity, Participant string
	CompletedActions      int
	Status                string
}

type award struct {
	Activity    string `gorm:"primaryKey"`
	Participant string `gorm:"primaryKey"`
	Points      int
}

func (award) TableName() string { return "activity_awards" }

func buildPlan() (*workflow.Plan[task, string], error) {
	awards := queue.NewEffectGroup(func(tx queue.Transaction, rows []award) error {
		db, ok := tx.(*gorm.DB)
		if !ok {
			return errors.New("award requires a GORM transaction")
		}
		return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
	})
	return workflow.Build(workflow.Spec[task, string]{
		Name: "activity-task", Version: "1", Start: "check-progress", ReuseLocalState: true,
		Steps: map[string]workflow.Step[task]{
			"check-progress": {Next: []string{"award-points"}, Run: func(_ context.Context, _ workflow.StepContext, state task) (workflow.Outcome[task], error) {
				if state.CompletedActions < 3 {
					state.Status = "goal not met"
					return workflow.Complete(state), nil
				}
				return workflow.ContinueUnchanged(state), nil
			}},
			"award-points": {Run: func(_ context.Context, _ workflow.StepContext, state task) (workflow.Outcome[task], error) {
				state.Status = "goal met"
				return workflow.CompleteWithGroupedEffect(state, awards(award{
					Activity: state.Activity, Participant: state.Participant, Points: 100,
				})), nil
			}},
		},
		Result: func(state task) string { return state.Status },
	})
}

func run() error {
	dir, err := os.MkdirTemp("", "stepharbor-activity-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "activity.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)

	store := gormqueue.Store{DB: db}
	if err := store.EnsureTables(ctx); err != nil {
		return err
	}
	if err := db.WithContext(ctx).AutoMigrate(&award{}); err != nil {
		return err
	}
	plan, err := buildPlan()
	if err != nil {
		return err
	}
	jobs := []struct {
		ID   string
		Task task
	}{
		{"lin-first", task{Activity: "launch-week", Participant: "lin", CompletedActions: 3}},
		{"lin-again", task{Activity: "launch-week", Participant: "lin", CompletedActions: 4}},
		{"sam-first", task{Activity: "launch-week", Participant: "sam", CompletedActions: 1}},
	}
	if err := store.Transact(ctx, func(tx queue.Transaction) error {
		for _, job := range jobs {
			if err := plan.Enqueue(ctx, store, tx, job.ID, job.Task.Participant, job.Task, time.Now().UTC()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	w, err := plan.NewWorker(store, nil, worker.Config{
		Poll: 20 * time.Millisecond, OnError: func(err error) { log.Print(err) },
	})
	if err != nil {
		return err
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w.Run(ctx)
	}()
	defer func() {
		cancel()
		<-stopped
	}()

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for _, job := range jobs {
		for {
			result, err := plan.LoadResult(ctx, store, job.ID)
			if err == nil {
				fmt.Printf("%s: %s\n", job.ID, result)
				break
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}
	var awards []award
	if err := db.WithContext(ctx).Order("activity, participant").Find(&awards).Error; err != nil {
		return err
	}
	for _, a := range awards {
		fmt.Printf("%s earned %d points in %s\n", a.Participant, a.Points, a.Activity)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
