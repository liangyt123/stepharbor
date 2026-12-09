# Market intelligence

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Run the demo

From the repository root (Go 1.25+, CGO and a C compiler):

```sh
go run ./examples/market-intelligence
```

Synthetic news and fictional company exposures are evaluated in three rounds; prints the direction, pricing context and evidence IDs. Start with `main.go`; the scenario tests exercise the same domain implementation.

## Overview

Map point-in-time news to company exposures, evaluate direct transmission, opposing evidence and pricing context in three rounds.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-market-intelligence.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example market-intelligence`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** retrieval, matching, rank, search, orchestration.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go test -v ./examples/market-intelligence
```

## Expected behavior

Nine evaluations, fictional positive/negative/uncertain cases, syndicated-source deduplication and future-evidence exclusion.

## Boundaries

Synthetic ordinal heuristic, not a calibrated prediction, live feed, or real historical backtest.

## Additional notes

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

## HTTP

Fixed synthetic point-in-time catalog; three rounds and nine evaluations, no live market data.

```sh
go run ./examples/market-intelligence
curl -fsS http://127.0.0.1:8100/analyses -H 'Content-Type: application/json' -d '{"id":"first"}'
curl -fsS http://127.0.0.1:8100/analyses/first
go test ./examples/market-intelligence
```

Data directory: `MARKET_DIR`.
