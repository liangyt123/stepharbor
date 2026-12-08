package main

import gormeffects "github.com/liangyt123/stepharbor/plugins/storage/gorm"

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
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
	awards := gormeffects.Effect(func(db *gorm.DB, rows []award) error {
		// Use the activity/participant primary key to make duplicate awards harmless.
		return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
	})
	return workflow.Build(workflow.Spec[task, string]{Codec: recordcodec.RecordOptions{}, Name: "activity-task", Version: "1", Start: "check-progress", ReuseLocalState: true,
		Steps: map[string]workflow.Step[task]{
			"check-progress": {Next: []string{"award-points"}, Run: func(_ context.Context, _ workflow.StepContext, state task) (workflow.Outcome[task], error) {
				// Business rule: fewer than three actions completes without awarding points.
				if state.CompletedActions < 3 {
					state.Status = "goal not met"
					return workflow.Complete(state), nil
				}
				return workflow.Continue(state, workflow.WithUnchanged()), nil
			}},
			"award-points": {Run: func(_ context.Context, _ workflow.StepContext, state task) (workflow.Outcome[task], error) {
				state.Status = "goal met"
				// Commit the award and terminal checkpoint together.
				return workflow.Complete(state, workflow.GroupedEffectOption(awards(award{
					Activity: state.Activity, Participant: state.Participant, Points: 100,
				}))), nil
			}},
		},
		Result: func(state task) string { return state.Status },
	})
}
