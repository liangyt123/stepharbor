// Package main demonstrates point-in-time news impact research.
// Its small, synthetic catalog is not a trading signal or a live data feed.
package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/matching"
	"github.com/liangyt123/stepharbor/plugins/retrieval"
	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type Event struct {
	ID, Topic                string
	PublishedAt, AvailableAt time.Time
}
type Company struct {
	Symbol, Topic, Exposure string
	Relevance               int
	KnownAt                 time.Time
}
type Document struct {
	ID, EventID, Symbol, Family, Dimension string
	PublishedAt, AvailableAt               time.Time
	Authority                              int
	Signal                                 int // signed ordinal evidence, not a return forecast
}
type Stage string

const (
	Mechanism Stage = "mechanism"
	Counter   Stage = "counter"
	Pricing   Stage = "pricing"
)

type Catalog struct {
	Companies []Company
	Documents []Document
}
type Assessment struct {
	Company                                    Company
	MechanismScore, CounterScore, PricingScore int
	MechanismCount, CounterCount, PricingCount int
	Conflicting                                bool
	EvidenceIDs                                []string
	Direction, PricingContext                  string
}
type Report struct {
	Event       Event
	AsOf        time.Time
	Round       int
	Assessments []Assessment
	Failed      int
}
type Hypothesis struct {
	Event   Event
	AsOf    time.Time
	Company Company
	Stage   Stage
	Result  Finding
}
type Finding struct {
	Symbol             string
	Stage              Stage
	Score              int
	Positive, Negative int
	EvidenceIDs        []string
}

func visible(published, available, asOf time.Time) bool {
	return !published.IsZero() && !available.IsZero() && !available.Before(published) && !published.After(asOf) && !available.After(asOf)
}
func checkEvent(event Event, asOf time.Time) error {
	if event.ID == "" || event.Topic == "" || asOf.IsZero() || !visible(event.PublishedAt, event.AvailableAt, asOf) {
		return errors.New("market: event not available at decision time")
	}
	return nil
}

// Match the event to point-in-time company exposures. Catalog entries are
// assumed versioned by the data provider; latest revised mappings must not
// be substituted for mappings that were actually known at AsOf.
func (c Catalog) targets(ctx context.Context, event Event, asOf time.Time, k int) ([]Company, error) {
	type query struct {
		Topic string
		AsOf  time.Time
	}
	if len(c.Companies) > 256 {
		return nil, errors.New("market: demo company catalog exceeds bound")
	}
	source := retrieval.MemorySource[query, Company]{Items: c.Companies, Shard: func(_ query, v Company) string { return v.Topic }}
	better := func(a, b retrieval.Scored[Company]) bool {
		if a.Score == b.Score {
			return a.Value.Symbol < b.Value.Symbol
		}
		return a.Score > b.Score
	}
	strategy, err := retrieval.NewStrategy(source, retrieval.ScanConfig[query, Company]{
		PageSize: 16, Concurrency: 2,
		Eligible: func(_ context.Context, q query, v Company) (bool, error) {
			return v.Topic == q.Topic && v.Symbol != "" && v.Relevance > 0 && !v.KnownAt.IsZero() && !v.KnownAt.After(q.AsOf), nil
		},
		Score:  func(_ context.Context, _ query, v Company) (float64, error) { return float64(v.Relevance), nil },
		Better: better,
	})
	if err != nil {
		return nil, err
	}
	// Reuse the ordinary retrieval and matching pipeline rather than a
	// separate company ranking algorithm. Keep only distinct symbols.
	pipeline := matching.NewRanker(
		func(ctx context.Context, q query) ([]retrieval.Scored[Company], error) {
			return strategy.TopK(ctx, q, max(1, len(c.Companies)))
		},
		func(_ context.Context, _ query, rows []retrieval.Scored[Company]) ([]retrieval.Scored[Company], error) {
			seen := map[string]bool{}
			return rank.Select(nil, rows, k, func(v retrieval.Scored[Company]) (retrieval.Scored[Company], bool) {
				if seen[v.Value.Symbol] {
					return v, false
				}
				seen[v.Value.Symbol] = true
				return v, true
			}, better), nil
		},
	)
	rows, err := pipeline.Match(ctx, query{event.Topic, asOf})
	if err != nil {
		return nil, err
	}
	out := make([]Company, len(rows))
	for i, r := range rows {
		out[i] = r.Value
	}
	return out, nil
}

// A source family identifies one originating report, not every syndicated
// copy. Filter by both event time and first available time BEFORE ranking.
func (c Catalog) evaluate(ctx context.Context, h Hypothesis) (Finding, error) {
	f := Finding{Symbol: h.Company.Symbol, Stage: h.Stage}
	if err := checkEvent(h.Event, h.AsOf); err != nil {
		return f, err
	}
	if h.Company.Topic != h.Event.Topic || h.Company.KnownAt.IsZero() || h.Company.KnownAt.After(h.AsOf) {
		return f, errors.New("market: exposure unavailable")
	}
	if h.Stage != Mechanism && h.Stage != Counter && h.Stage != Pricing {
		return f, errors.New("market: unknown stage")
	}
	if len(c.Documents) > 256 {
		return f, errors.New("market: demo evidence catalog exceeds bound")
	}
	betterDoc := func(a, b Document) bool {
		if a.Authority != b.Authority {
			return a.Authority > b.Authority
		}
		if !a.AvailableAt.Equal(b.AvailableAt) {
			return a.AvailableAt.After(b.AvailableAt)
		}
		return a.ID < b.ID
	}
	unique := map[string]Document{}
	for _, d := range c.Documents {
		if err := ctx.Err(); err != nil {
			return f, err
		}
		if d.EventID != h.Event.ID || d.Symbol != h.Company.Symbol || d.Dimension != string(h.Stage) || !visible(d.PublishedAt, d.AvailableAt, h.AsOf) {
			continue
		}
		if d.ID == "" || d.Family == "" || d.Authority < 1 || d.Authority > 3 || d.Signal < -2 || d.Signal > 2 {
			return f, errors.New("market: invalid evidence")
		}
		if prior, ok := unique[d.Family]; !ok || betterDoc(d, prior) {
			unique[d.Family] = d
		}
	}
	docs := make([]Document, 0, len(unique))
	for _, d := range unique {
		docs = append(docs, d)
	}
	// Select positive and negative evidence independently: a pile of
	// supportive articles must not crowd out high-quality counterevidence.
	for _, sign := range []int{1, -1, 0} {
		best := rank.Select(nil, docs, 3, func(d Document) (Document, bool) {
			return d, (sign == 1 && d.Signal > 0) || (sign == -1 && d.Signal < 0) || (sign == 0 && d.Signal == 0)
		}, betterDoc)
		for _, d := range best {
			f.Score += d.Signal
			if d.Signal > 0 {
				f.Positive++
			}
			if d.Signal < 0 {
				f.Negative++
			}
			f.EvidenceIDs = append(f.EvidenceIDs, d.ID)
		}
	}
	return f, nil
}

func (c Catalog) Child() (*workflow.Plan[Hypothesis, Finding], error) {
	return workflow.Build(workflow.Spec[Hypothesis, Finding]{Codec: recordcodec.RecordOptions{}, Name: "market-evaluation", Version: "1", Start: "evaluate",
		Result: func(h Hypothesis) Finding { return h.Result },
		Steps: map[string]workflow.Step[Hypothesis]{"evaluate": {Run: func(ctx context.Context, _ workflow.StepContext, h Hypothesis) (workflow.Outcome[Hypothesis], error) {
			result, err := c.evaluate(ctx, h)
			if err != nil {
				return workflow.Outcome[Hypothesis]{}, err
			}
			h.Result = result
			return workflow.Complete(h), nil
		}}},
	})
}

func (c Catalog) Strategy() search.Strategy[Report, Hypothesis, Finding] {
	return search.Strategy[Report, Hypothesis, Finding]{
		Generate: func(ctx context.Context, r Report, limit int) ([]Hypothesis, error) {
			if err := checkEvent(r.Event, r.AsOf); err != nil {
				return nil, err
			}
			stage := Mechanism
			var targets []Company
			if r.Round == 0 {
				// Limit initial fan-out to three firms so all three evidence stages
				// fit the nine-evaluation demonstration budget.
				var err error
				targets, err = c.targets(ctx, r.Event, r.AsOf, min(3, limit))
				if err != nil {
					return nil, err
				}
			} else if r.Round == 1 || r.Round == 2 {
				if r.Round == 1 {
					stage = Counter
				} else {
					stage = Pricing
				}
				for _, a := range r.Assessments {
					targets = append(targets, a.Company)
				}
			} else {
				return nil, nil
			}
			if len(targets) > limit {
				return nil, errors.New("market: insufficient budget for full evidence stage")
			}
			out := make([]Hypothesis, len(targets))
			for i, v := range targets {
				out[i] = Hypothesis{Event: r.Event, AsOf: r.AsOf, Company: v, Stage: stage}
			}
			return out, nil
		},
		Update: func(_ context.Context, r Report, rows []search.Evaluation[Hypothesis, Finding]) (Report, error) {
			if r.Round == 0 {
				for _, row := range rows {
					r.Assessments = append(r.Assessments, Assessment{Company: row.Candidate.Company})
				}
			}
			if len(rows) != len(r.Assessments) {
				return r, errors.New("market: incomplete evidence stage")
			}
			for i, row := range rows {
				a := &r.Assessments[i]
				if row.Candidate.Company.Symbol != a.Company.Symbol {
					return r, errors.New("market: candidate mismatch")
				}
				if row.Failed || row.Cancelled {
					r.Failed++
					continue
				}
				f := row.Value
				if f.Symbol != a.Company.Symbol || f.Stage != row.Candidate.Stage {
					return r, errors.New("market: result identity mismatch")
				}
				if f.Stage != Pricing && f.Positive > 0 && f.Negative > 0 {
					a.Conflicting = true
				}
				a.EvidenceIDs = append(a.EvidenceIDs, f.EvidenceIDs...)
				switch f.Stage {
				case Mechanism:
					a.MechanismScore = f.Score
					a.MechanismCount = len(f.EvidenceIDs)
				case Counter:
					a.CounterScore = f.Score
					a.CounterCount = len(f.EvidenceIDs)
				case Pricing:
					a.PricingScore = f.Score
					a.PricingCount = len(f.EvidenceIDs)
				default:
					return r, fmt.Errorf("market: unknown result stage %q", f.Stage)
				}
			}
			r.Round++
			if r.Round == 3 {
				for i := range r.Assessments {
					a := &r.Assessments[i]
					if (a.MechanismScore > 0 && a.CounterScore < 0) || (a.MechanismScore < 0 && a.CounterScore > 0) {
						a.Conflicting = true
					}
					a.Direction = "uncertain"
					// This is a transparent ordinal heuristic; do not call it a
					// probability or use it as a calibrated investment signal.
					if a.MechanismCount > 0 && a.CounterCount > 0 && r.Failed == 0 {
						score := a.MechanismScore + a.CounterScore
						if score >= 2 {
							a.Direction = "positive"
						} else if score <= -2 {
							a.Direction = "negative"
						}
					}
					a.PricingContext = "unknown"
					if a.PricingCount > 0 && r.Failed == 0 {
						if a.PricingScore < 0 {
							a.PricingContext = "anticipated"
						} else if a.PricingScore > 0 {
							a.PricingContext = "potential_surprise"
						}
					}
				}
			}
			return r, nil
		},
		Stop: func(r Report) bool { return r.Round >= 3 },
	}
}
