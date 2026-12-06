// Activity tasks award points once when a participant meets an activity goal.
// Award points when a participant meets a goal, without duplicating the award.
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
	// Group business writes in the same SQL transaction as the durable transition.
	awards := queue.NewEffectGroup(func(tx queue.Transaction, rows []award) error {
		db, ok := tx.(*gorm.DB)
		if !ok {
			return errors.New("award requires a GORM transaction")
		}
		// Use the activity/participant primary key to make duplicate awards harmless.
		return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
	})
	return workflow.Build(workflow.Spec[task, string]{
		Name: "activity-task", Version: "1", Start: "check-progress", ReuseLocalState: true,
		Steps: map[string]workflow.Step[task]{
			"check-progress": {Next: []string{"award-points"}, Run: func(_ context.Context, _ workflow.StepContext, state task) (workflow.Outcome[task], error) {
				// Business rule: fewer than three actions completes without awarding points.
				if state.CompletedActions < 3 {
					state.Status = "goal not met"
					return workflow.Complete(state), nil
				}
				return workflow.ContinueUnchanged(state), nil
			}},
			"award-points": {Run: func(_ context.Context, _ workflow.StepContext, state task) (workflow.Outcome[task], error) {
				state.Status = "goal met"
				// Commit the award and terminal checkpoint together.
				return workflow.CompleteWithGroupedEffect(state, awards(award{
					Activity: state.Activity, Participant: state.Participant, Points: 100,
				})), nil
			}},
		},
		Result: func(state task) string { return state.Status },
	})
}

func run() error {
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-activity-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Set a deadline for the demo's lifetime and its work.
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
	// Submit qualifying, duplicate, and nonqualifying cases to demonstrate the rule.
	jobs := []struct {
		ID   string
		Task task
	}{
		{"lin-first", task{Activity: "launch-week", Participant: "lin", CompletedActions: 3}},
		{"lin-again", task{Activity: "launch-week", Participant: "lin", CompletedActions: 4}},
		{"sam-first", task{Activity: "launch-week", Participant: "sam", CompletedActions: 1}},
	}
	// Enqueue the initial checkpoints atomically.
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
	// Use the low-level worker to demonstrate transactional business effects.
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
			// Read the persisted outcome; the example polls until it becomes available.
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
