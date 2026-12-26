// Run an offline, deterministic System 1 harness for a simulated toy cart.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	record "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type caseReport struct {
	Name                 scenario
	Policy, Park, Cruise result
}

type report struct {
	Seed  uint32
	Cases []caseReport
}

func runCases(ctx context.Context, r report) (report, error) {
	for _, s := range scenarios {
		c := controller{}
		p, err := runWorld(ctx, s, r.Seed, c.step)
		if err != nil {
			return r, err
		}
		h, err := runWorld(ctx, s, r.Seed, func(int, observation) int { return 0 })
		if err != nil {
			return r, err
		}
		f, err := runWorld(ctx, s, r.Seed, func(int, observation) int { return 2 })
		if err != nil {
			return r, err
		}
		r.Cases = append(r.Cases, caseReport{s, p, h, f})
	}
	return r, nil
}

func verify(ctx context.Context, r report) (report, error) {
	if len(r.Cases) != len(scenarios) {
		return r, fmt.Errorf("missing scenario results")
	}
	for i, cr := range r.Cases {
		if cr.Name != scenarios[i] {
			return r, fmt.Errorf("unexpected scenario at row %d", i)
		}
		c := controller{}
		again, err := runWorld(ctx, cr.Name, r.Seed, c.step)
		if err != nil {
			return r, err
		}
		p := cr.Policy
		if p != again {
			return r, fmt.Errorf("%s: replay differs", cr.Name)
		}
		if p.Collisions != 0 || p.BlindMoves != 0 || p.Done != (cr.Name != permanent) {
			return r, fmt.Errorf("%s: policy invariant failed", cr.Name)
		}
		if cr.Park.Done || cr.Park.Position != 0 {
			return r, fmt.Errorf("%s: parked control moved", cr.Name)
		}
		if cr.Name == shutter && (cr.Cruise.Collisions == 0 || p.Slow == 0) {
			return r, fmt.Errorf("%s: gate not exercised", cr.Name)
		}
		if (cr.Name == permanent || cr.Name == dropouts) && cr.Cruise.BlindMoves == 0 {
			return r, fmt.Errorf("%s: invalid-input control did not move", cr.Name)
		}
		if cr.Name == permanent && (p.Ticks != budget || p.Position != 6 || p.MaxHold != budget-4) {
			return r, fmt.Errorf("%s: watchdog did not hold", cr.Name)
		}
	}
	return r, nil
}

func evaluate(ctx context.Context, seed uint32) (report, error) {
	plan, err := workflow.Flow(record.RecordOptions{}, "warehouse-cart", "1", func(r report) report { return r },
		workflow.Compute("simulate", runCases), workflow.Compute("replay-audit", verify))
	if err != nil {
		return report{}, err
	}
	return plan.Run(ctx, report{Seed: seed}, workflow.WithMaxSteps(2))
}

func printReport(w io.Writer, r report) {
	fmt.Fprintf(w, "system1-sim/v1 seed=%d budget=%d (virtual ticks)\n", r.Seed, budget)
	fmt.Fprintln(w, "scene policy ticks cell stop max-hold slow contacts blind trace-prefix")
	for _, c := range r.Cases {
		for _, p := range []struct {
			name string
			r    result
		}{{"reflex", c.Policy}, {"park", c.Park}, {"cruise", c.Cruise}} {
			fmt.Fprintf(w, "%s %s %d %d %d %d %d %d %d %.12s\n", c.Name, p.name, p.r.Ticks, p.r.Position, p.r.Stops, p.r.MaxHold, p.r.Slow, p.r.Collisions, p.r.BlindMoves, p.r.Trace)
		}
	}
	fmt.Fprintln(w, "PASS: recoverable missions completed; permanent fault held; replay matched")
}

func main() {
	seed := flag.Uint64("seed", 7, "reproducible scenario seed (uint32)")
	flag.Parse()
	if flag.NArg() != 0 || *seed > 1<<32-1 {
		fmt.Fprintln(os.Stderr, "expected only -seed 0..4294967295")
		os.Exit(2)
	}
	r, err := evaluate(context.Background(), uint32(*seed))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	printReport(os.Stdout, r)
}
