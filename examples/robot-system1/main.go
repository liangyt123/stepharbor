// Run an offline, deterministic System 1 harness for a simulated toy cart.
package main

import (
	"github.com/liangyt123/stepharbor/examples/robot-system1/internal/reflex"

	"context"
	"flag"
	"fmt"
	"io"
	"os"

	record "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type caseReport struct {
	Name                           scenario
	Policy, Cautious, Park, Cruise result
}

type report struct {
	Seed  uint32
	Cases []caseReport
}

// The competent control sees identical observations and uses identical arming
// and fault checks. It caps the accepted move at one cell; only speed differs.
func guardedRun(ctx context.Context, s scenario, seed uint32, cap int) (result, error) {
	c := reflex.Controller{}
	return runWorld(ctx, s, seed, func(t int, o reflex.Observation) int { return min(cap, c.Step(t, o)) })
}

func runCases(ctx context.Context, r report) (report, error) {
	for _, s := range scenarios {
		p, err := guardedRun(ctx, s, r.Seed, 2)
		if err != nil {
			return r, err
		}
		safe, err := guardedRun(ctx, s, r.Seed, 1)
		if err != nil {
			return r, err
		}
		h, err := runWorld(ctx, s, r.Seed, func(int, reflex.Observation) int { return 0 })
		if err != nil {
			return r, err
		}
		f, err := runWorld(ctx, s, r.Seed, func(int, reflex.Observation) int { return 2 })
		if err != nil {
			return r, err
		}
		r.Cases = append(r.Cases, caseReport{s, p, safe, h, f})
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
		for _, g := range []struct {
			speed    int
			observed result
		}{{1, cr.Cautious}, {2, cr.Policy}} {
			again, err := guardedRun(ctx, cr.Name, r.Seed, g.speed)
			if err != nil {
				return r, err
			}
			p := g.observed
			if p != again {
				return r, fmt.Errorf("%s/speed%d: replay differs", cr.Name, g.speed)
			}
			if p.Collisions != 0 || p.BlindMoves != 0 || p.Done != (cr.Name != permanent) {
				return r, fmt.Errorf("%s/speed%d: mission invariant failed", cr.Name, g.speed)
			}
			if cr.Name == permanent && (p.Ticks != budget || p.Position != 3*g.speed || p.MaxHold != budget-4) {
				return r, fmt.Errorf("%s/speed%d: watchdog did not hold", cr.Name, g.speed)
			}
		}
		for _, n := range []struct {
			cmd   int
			value result
		}{{0, cr.Park}, {2, cr.Cruise}} {
			again, e := runWorld(ctx, cr.Name, r.Seed, func(int, reflex.Observation) int { return n.cmd })
			if e != nil {
				return r, e
			}
			if n.value != again {
				return r, fmt.Errorf("%s/control%d: replay differs", cr.Name, n.cmd)
			}
		}
		if cr.Park.Done || cr.Park.Position != 0 {
			return r, fmt.Errorf("%s: parked control moved", cr.Name)
		}
		if cr.Name == shutter && (cr.Cruise.Collisions == 0 || cr.Policy.Slow == 0) {
			return r, fmt.Errorf("%s: gate not exercised", cr.Name)
		}
		if (cr.Name == permanent || cr.Name == dropouts || cr.Name == compound) && cr.Cruise.BlindMoves == 0 {
			return r, fmt.Errorf("%s: invalid-input control did not move", cr.Name)
		}
		if cr.Name == compound && cr.Cruise.Collisions != 2 {
			return r, fmt.Errorf("%s: two gates not exercised", cr.Name)
		}
	}
	return r, nil
}

func evaluate(ctx context.Context, seed uint32) (report, error) {
	plan, err := workflow.Flow(record.RecordOptions{}, "warehouse-cart", "2", func(r report) report { return r },
		workflow.Compute("simulate", runCases), workflow.Compute("replay-audit", verify))
	if err != nil {
		return report{}, err
	}
	return plan.Run(ctx, report{Seed: seed}, workflow.WithMaxSteps(2))
}

func printReport(w io.Writer, r report) {
	fmt.Fprintf(w, "system1-sim/v2 seed=%d budgets=%d/%d (virtual ticks)\n", r.Seed, budget, longBudget)
	fmt.Fprintln(w, "scene policy ticks cell stop max-hold slow contacts blind trace-prefix")
	for _, c := range r.Cases {
		for _, p := range []struct {
			name string
			r    result
		}{{"reflex", c.Policy}, {"cautious", c.Cautious}, {"park", c.Park}, {"cruise", c.Cruise}} {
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
