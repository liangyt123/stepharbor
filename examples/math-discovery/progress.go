package main

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
)

// Progress is deliberately sent to stderr: stdout remains a single JSON report.
func progress(c Config, format string, args ...any) {
	if c.Progress {
		log.Printf("[research %s] %s", c.ID, fmt.Sprintf(format, args...))
	}
}

func graphProgress(c Config) func(dag.GraphSnapshot) {
	if !c.Progress {
		return nil
	}
	return func(s dag.GraphSnapshot) {
		var queued []string
		failed, blocked := 0, 0
		for _, n := range s.Nodes {
			switch n.Status {
			case dag.Queued:
				queued = append(queued, n.ID)
			case dag.Failed:
				failed++
			case dag.Blocked:
				blocked++
			}
		}
		progress(c, "DAG terminal=%d/%d admitted (limit=%d) in-flight=%d failed=%d blocked=%d sealed=%t queued=%s", s.Terminal, len(s.Nodes), s.MaxNodes, s.InFlight, failed, blocked, s.Sealed, strings.Join(queued, ","))
	}
}

func roleModel(c Config, role string) string {
	switch role {
	case "plan":
		if c.PlanModel != "" {
			return c.PlanModel
		}
	case "review":
		if c.ReviewModel != "" {
			return c.ReviewModel
		}
	}
	return c.Model
}

func elapsed(start time.Time) time.Duration { return time.Since(start).Round(time.Second) }
