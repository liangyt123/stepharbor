package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"stepharbor/src/workflow"
)

type state struct {
	Text string
}

func main() {
	plan, err := workflow.Build(workflow.Spec[state, string]{
		Name: "greeting", Version: "1", Start: "normalize",
		Steps: map[string]workflow.Step[state]{
			"normalize": {Next: []string{"greet", "default"}, Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				s.Text = strings.TrimSpace(s.Text)
				if s.Text == "" {
					return workflow.GoTo(s, "default"), nil
				}
				return workflow.GoTo(s, "greet"), nil
			}},
			"greet": {Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				s.Text = "Hello, " + s.Text + "!"
				return workflow.Complete(s), nil
			}},
			"default": {Run: func(_ context.Context, _ workflow.StepContext, s state) (workflow.Outcome[state], error) {
				s.Text = "Hello, world!"
				return workflow.Complete(s), nil
			}},
		},
		Result: func(s state) string { return s.Text },
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, input := range []string{" StepHarbor ", " "} {
		current := plan.Start()
		s := state{Text: input}
		for {
			out, err := plan.Execute(context.Background(), current, workflow.StepContext{}, s)
			if err != nil {
				log.Fatal(err)
			}
			s = out.State
			if out.Complete {
				fmt.Println(plan.Result(s))
				break
			}
			current = out.Next
		}
	}
}
