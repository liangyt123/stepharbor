# Point-in-time market intelligence harness

A synthetic news event is mapped to affected company exposures using
retrieval and matching. The generic durable search drives three parallel
evidence rounds: direct transmission, alternative explanations/counter
evidence, and whether the event was anticipated. Rank bounds evidence
selection. No engine, worker or database implementation is added.

Run: `go test -v ./examples/market-intelligence`.

This is a deterministic demonstration, not an investment model. Company
symbols and reports are fictional. Signed ordinal evidence and direction
labels are heuristics, not return forecasts, probabilities or trading
recommendations. There is no live news provider or market feed. Both
publication and first-available timestamps must precede the decision
cutoff. Source families deduplicate syndicated reports; opposing evidence
is selected separately. Pricing context is intentionally separate from
fundamental impact. A missing or failed stage must not manufacture a
positive or negative conclusion.

A production adapter must preserve immutable, versioned point-in-time
news, company exposures, source provenance and observed market data.
Historical evaluation must use a later label window isolated from the
analysis inputs and account for market/industry returns, latency, costs
and selection bias. The included synthetic validation cannot establish
predictive accuracy or alpha.
