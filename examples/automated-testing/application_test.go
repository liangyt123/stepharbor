package main

import (
	"context"
	"os"
	"testing"
	"time"
)

// Exercise the actual public application path, including infrastructure
// retries and release gating, instead of only the underlying strategy.
func TestApplicationReleaseGate(t *testing.T) {
	for _, tc := range []struct {
		name       string
		regression bool
		outage     bool
		transient  bool
		approved   bool
	}{
		{name: "healthy", approved: true},
		{name: "transient", transient: true, approved: true},
		{name: "regression", regression: true},
		{name: "persistent-outage", outage: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			p := demoPipeline(tc.regression, tc.outage, tc.transient)
			report, dir, err := runPipeline(ctx, p)
			if dir != "" {
				defer os.RemoveAll(dir)
			}
			if err != nil {
				t.Fatal(err)
			}
			if releaseGate(report) != tc.approved {
				t.Fatalf("unexpected release decision: %+v", report)
			}
			if tc.approved {
				wantRounds, wantAttempts := 3, 14
				if tc.transient {
					wantRounds, wantAttempts = 4, 15
				}
				if report.Round != wantRounds || report.Issued != wantAttempts {
					t.Fatalf("rounds=%d attempts=%d", report.Round, report.Issued)
				}
			}
			if !tc.approved {
				for _, row := range report.Data.History {
					if row.Stage != "unit" {
						t.Fatalf("downstream stage ran after blocked release: %+v", row)
					}
				}
			}
		})
	}
}

func TestApplicationRejectsInvalidPipeline(t *testing.T) {
	p := demoPipeline(false, false, false)
	p.Stages = nil
	_, dir, err := runPipeline(context.Background(), p)
	if dir != "" {
		defer os.RemoveAll(dir)
	}
	if err == nil || dir != "" {
		t.Fatalf("invalid pipeline reached runtime setup: dir=%q err=%v", dir, err)
	}
}
