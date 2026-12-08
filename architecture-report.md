# Architecture audit

Packages: 88; import edges: 548; findings: 316; new/worse: 316.

Metrics are source-level estimates, not proof of semantic equivalence. Forwarders and complexity are review candidates.

| Package | Functions | Exports | Fan-in | Fan-out | Depth |
|---|---:|---:|---:|---:|---:|
| github.com/liangyt123/stepharbor | 59 | 63 | 25 | 11 | 6 |
| github.com/liangyt123/stepharbor/cmd/stepharbor | 3 | 0 | 0 | 6 | 9 |
| github.com/liangyt123/stepharbor/examples/activity-task | 8 | 2 | 0 | 8 | 9 |
| github.com/liangyt123/stepharbor/examples/agent-harness | 7 | 5 | 0 | 7 | 9 |
| github.com/liangyt123/stepharbor/examples/auto-optimizer | 5 | 0 | 0 | 10 | 9 |
| github.com/liangyt123/stepharbor/examples/automated-testing | 18 | 17 | 0 | 12 | 9 |
| github.com/liangyt123/stepharbor/examples/deep-research | 5 | 0 | 0 | 9 | 9 |
| github.com/liangyt123/stepharbor/examples/durable-review | 3 | 0 | 0 | 9 | 5 |
| github.com/liangyt123/stepharbor/examples/group-chat | 13 | 1 | 0 | 8 | 9 |
| github.com/liangyt123/stepharbor/examples/internal/demoruntime | 8 | 9 | 13 | 6 | 7 |
| github.com/liangyt123/stepharbor/examples/internal/exampletest | 7 | 9 | 0 | 9 | 6 |
| github.com/liangyt123/stepharbor/examples/market-intelligence | 9 | 14 | 0 | 11 | 9 |
| github.com/liangyt123/stepharbor/examples/math-discovery | 129 | 28 | 0 | 20 | 9 |
| github.com/liangyt123/stepharbor/examples/model-training | 20 | 7 | 0 | 12 | 9 |
| github.com/liangyt123/stepharbor/examples/multi-agent | 4 | 0 | 0 | 8 | 9 |
| github.com/liangyt123/stepharbor/examples/payment | 20 | 1 | 0 | 7 | 9 |
| github.com/liangyt123/stepharbor/examples/postmatch | 19 | 5 | 0 | 20 | 5 |
| github.com/liangyt123/stepharbor/examples/quickstart | 3 | 0 | 0 | 4 | 9 |
| github.com/liangyt123/stepharbor/examples/quickstart/pipeline | 2 | 0 | 0 | 4 | 9 |
| github.com/liangyt123/stepharbor/examples/quickstart/task | 2 | 0 | 0 | 2 | 9 |
| github.com/liangyt123/stepharbor/examples/room-recommendation | 3 | 0 | 0 | 5 | 8 |
| github.com/liangyt123/stepharbor/examples/scientific-discovery | 8 | 0 | 0 | 16 | 9 |
| github.com/liangyt123/stepharbor/examples/self-ci | 17 | 1 | 0 | 7 | 8 |
| github.com/liangyt123/stepharbor/examples/streaming-etl | 4 | 0 | 0 | 11 | 9 |
| github.com/liangyt123/stepharbor/examples/voice-matching | 3 | 0 | 0 | 4 | 8 |
| github.com/liangyt123/stepharbor/examples/voice-room | 18 | 0 | 0 | 11 | 5 |
| github.com/liangyt123/stepharbor/internal/faulttest | 15 | 29 | 0 | 1 | 1 |
| github.com/liangyt123/stepharbor/internal/scenariotest | 13 | 10 | 1 | 1 | 3 |
| github.com/liangyt123/stepharbor/plugins/admission | 3 | 5 | 0 | 2 | 2 |
| github.com/liangyt123/stepharbor/plugins/artifact | 6 | 12 | 4 | 0 | 0 |
| github.com/liangyt123/stepharbor/plugins/budget/redis | 8 | 7 | 0 | 1 | 1 |
| github.com/liangyt123/stepharbor/plugins/budget/sql | 8 | 8 | 1 | 1 | 1 |
| github.com/liangyt123/stepharbor/plugins/cache | 37 | 52 | 5 | 3 | 2 |
| github.com/liangyt123/stepharbor/plugins/cache/redis | 22 | 21 | 0 | 1 | 3 |
| github.com/liangyt123/stepharbor/plugins/cache/ristretto | 45 | 48 | 1 | 2 | 3 |
| github.com/liangyt123/stepharbor/plugins/cache/vectors | 4 | 6 | 1 | 4 | 4 |
| github.com/liangyt123/stepharbor/plugins/codec/record | 4 | 12 | 24 | 0 | 0 |
| github.com/liangyt123/stepharbor/plugins/codec/vector | 6 | 6 | 0 | 0 | 0 |
| github.com/liangyt123/stepharbor/plugins/executor | 21 | 33 | 6 | 1 | 1 |
| github.com/liangyt123/stepharbor/plugins/executor/sqlledger | 21 | 18 | 1 | 2 | 2 |
| github.com/liangyt123/stepharbor/plugins/harness | 7 | 12 | 3 | 5 | 8 |
| github.com/liangyt123/stepharbor/plugins/harness/deepseek | 7 | 6 | 0 | 2 | 9 |
| github.com/liangyt123/stepharbor/plugins/http/gin | 4 | 4 | 1 | 0 | 0 |
| github.com/liangyt123/stepharbor/plugins/knowledge | 4 | 9 | 2 | 0 | 0 |
| github.com/liangyt123/stepharbor/plugins/knowledge/sqlite | 6 | 7 | 1 | 1 | 1 |
| github.com/liangyt123/stepharbor/plugins/lean | 23 | 18 | 1 | 1 | 2 |
| github.com/liangyt123/stepharbor/plugins/llm | 6 | 7 | 3 | 1 | 3 |
| github.com/liangyt123/stepharbor/plugins/llm/ollama | 2 | 2 | 1 | 2 | 4 |
| github.com/liangyt123/stepharbor/plugins/matching | 9 | 15 | 5 | 2 | 4 |
| github.com/liangyt123/stepharbor/plugins/observability/pprof | 2 | 1 | 0 | 0 | 0 |
| github.com/liangyt123/stepharbor/plugins/observability/prometheus | 8 | 9 | 1 | 4 | 3 |
| github.com/liangyt123/stepharbor/plugins/optimizer | 1 | 1 | 0 | 1 | 4 |
| github.com/liangyt123/stepharbor/plugins/recovery/http | 1 | 1 | 1 | 1 | 2 |
| github.com/liangyt123/stepharbor/plugins/retrieval | 13 | 17 | 5 | 4 | 4 |
| github.com/liangyt123/stepharbor/plugins/sage | 9 | 10 | 1 | 0 | 0 |
| github.com/liangyt123/stepharbor/plugins/search | 15 | 26 | 1 | 6 | 7 |
| github.com/liangyt123/stepharbor/plugins/storage/application | 7 | 4 | 4 | 8 | 7 |
| github.com/liangyt123/stepharbor/plugins/storage/dagsql | 21 | 17 | 1 | 5 | 3 |
| github.com/liangyt123/stepharbor/plugins/storage/gorm | 64 | 38 | 21 | 1 | 1 |
| github.com/liangyt123/stepharbor/plugins/storage/memory | 78 | 57 | 1 | 3 | 5 |
| github.com/liangyt123/stepharbor/plugins/storage/orchestration | 60 | 43 | 3 | 4 | 5 |
| github.com/liangyt123/stepharbor/plugins/storage/preset | 7 | 8 | 15 | 6 | 8 |
| github.com/liangyt123/stepharbor/plugins/storage/redis | 69 | 63 | 5 | 2 | 2 |
| github.com/liangyt123/stepharbor/plugins/tuning | 1 | 1 | 0 | 2 | 7 |
| github.com/liangyt123/stepharbor/src/batch | 34 | 42 | 4 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/budget | 10 | 29 | 3 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/codec | 0 | 2 | 3 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/dag | 3 | 25 | 10 | 2 | 2 |
| github.com/liangyt123/stepharbor/src/dag/model | 6 | 22 | 4 | 1 | 1 |
| github.com/liangyt123/stepharbor/src/engine | 10 | 13 | 4 | 6 | 4 |
| github.com/liangyt123/stepharbor/src/httpkit | 17 | 25 | 21 | 4 | 2 |
| github.com/liangyt123/stepharbor/src/lifecycle | 4 | 9 | 8 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/middleware | 3 | 5 | 0 | 3 | 3 |
| github.com/liangyt123/stepharbor/src/operation | 17 | 18 | 9 | 4 | 1 |
| github.com/liangyt123/stepharbor/src/orchestration | 13 | 36 | 6 | 2 | 4 |
| github.com/liangyt123/stepharbor/src/queue | 13 | 70 | 28 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/rank | 6 | 6 | 10 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/recovery | 8 | 11 | 7 | 1 | 1 |
| github.com/liangyt123/stepharbor/src/resource | 3 | 5 | 3 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/scheduler | 55 | 65 | 12 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/search | 4 | 15 | 10 | 2 | 5 |
| github.com/liangyt123/stepharbor/src/service | 19 | 24 | 3 | 4 | 7 |
| github.com/liangyt123/stepharbor/src/service/wire | 7 | 15 | 2 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/similarity | 6 | 7 | 2 | 1 | 1 |
| github.com/liangyt123/stepharbor/src/tracing | 1 | 4 | 3 | 0 | 0 |
| github.com/liangyt123/stepharbor/src/worker | 54 | 16 | 15 | 4 | 2 |
| github.com/liangyt123/stepharbor/src/workflow | 47 | 53 | 31 | 5 | 3 |
| github.com/liangyt123/stepharbor/tools/architecture-audit | 8 | 5 | 0 | 0 | 0 |

## New or worsened findings

- **complexity** cmd/stepharbor/main.go:39 — github.com/liangyt123/stepharbor/cmd/stepharbor.run (20 / 15): AST threshold exceeded; review before splitting
- **complexity** cmd/stepharbor/main.go:101 — github.com/liangyt123/stepharbor/cmd/stepharbor.serve (21 / 15): AST threshold exceeded; review before splitting
- **forwarder** dag.go:76 — github.com/liangyt123/stepharbor.GraphHandle.RunID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** dag.go:125 — github.com/liangyt123/stepharbor.GraphHandle.Submit (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** dag.go:129 — github.com/liangyt123/stepharbor.GraphHandle.Create (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** examples/agent-harness/main.go:32 — github.com/liangyt123/stepharbor/examples/agent-harness.run (20 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/auto-optimizer/service.go:26 — github.com/liangyt123/stepharbor/examples/auto-optimizer.openService (17 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/automated-testing/graph.go:62 — github.com/liangyt123/stepharbor/examples/automated-testing.matrixGraphPlan (28 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/automated-testing/pipeline.go:82 — github.com/liangyt123/stepharbor/examples/automated-testing.validatePipeline (21 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/automated-testing/pipeline.go:117 — github.com/liangyt123/stepharbor/examples/automated-testing.MatrixStrategy (31 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/automated-testing/pipeline.go:215 — github.com/liangyt123/stepharbor/examples/automated-testing.MatrixChild (22 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/automated-testing/runner.go:41 — github.com/liangyt123/stepharbor/examples/automated-testing.matrixRunner.ServeHTTP (20 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/automated-testing/service.go:130 — github.com/liangyt123/stepharbor/examples/automated-testing.testingService.submit (16 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/deep-research/dag.go:36 — github.com/liangyt123/stepharbor/examples/deep-research.researchGraphPlan (17 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/deep-research/research.go:22 — github.com/liangyt123/stepharbor/examples/deep-research.plans (18 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/deep-research/service.go:28 — github.com/liangyt123/stepharbor/examples/deep-research.openService (24 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/deep-research/service.go:28 — github.com/liangyt123/stepharbor/examples/deep-research.openService (107 / 100): AST threshold exceeded; review before splitting
- **complexity** examples/durable-review/main.go:38 — github.com/liangyt123/stepharbor/examples/durable-review.run (17 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/group-chat/api.go:15 — github.com/liangyt123/stepharbor/examples/group-chat.chatService.routes (20 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/group-chat/fanout.go:51 — github.com/liangyt123/stepharbor/examples/group-chat.bindChat (23 / 15): AST threshold exceeded; review before splitting
- **forwarder** examples/internal/demoruntime/runtime.go:87 — github.com/liangyt123/stepharbor/examples/internal/demoruntime.Submit (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** examples/market-intelligence/harness.go:145 — github.com/liangyt123/stepharbor/examples/market-intelligence.Catalog.evaluate (35 / 15): AST threshold exceeded; review before splitting
- **forwarder** examples/market-intelligence/harness.go:207 — github.com/liangyt123/stepharbor/examples/market-intelligence.Catalog.Child (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** examples/market-intelligence/harness.go:221 — github.com/liangyt123/stepharbor/examples/market-intelligence.Catalog.Strategy (40 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/market-intelligence/harness.go:221 — github.com/liangyt123/stepharbor/examples/market-intelligence.Catalog.Strategy (110 / 100): AST threshold exceeded; review before splitting
- **nesting** examples/market-intelligence/harness.go:221 — github.com/liangyt123/stepharbor/examples/market-intelligence.Catalog.Strategy (5 / 4): AST threshold exceeded; review before splitting
- **complexity** examples/market-intelligence/service.go:28 — github.com/liangyt123/stepharbor/examples/market-intelligence.openService (17 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/benchmark_decision.go:61 — github.com/liangyt123/stepharbor/examples/math-discovery.chooseResearch (21 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/equality.go:36 — github.com/liangyt123/stepharbor/examples/math-discovery.walk (33 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/equality.go:105 — github.com/liangyt123/stepharbor/examples/math-discovery.inspectEquality (21 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/explore.go:80 — github.com/liangyt123/stepharbor/examples/math-discovery.explore (47 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/math-discovery/explore.go:80 — github.com/liangyt123/stepharbor/examples/math-discovery.explore (150 / 100): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/knowledge.go:20 — github.com/liangyt123/stepharbor/examples/math-discovery.loadHints (21 / 15): AST threshold exceeded; review before splitting
- **nesting** examples/math-discovery/knowledge.go:20 — github.com/liangyt123/stepharbor/examples/math-discovery.loadHints (5 / 4): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/knowledge.go:66 — github.com/liangyt123/stepharbor/examples/math-discovery.saveHints (20 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/lemma_replay.go:23 — github.com/liangyt123/stepharbor/examples/math-discovery.combinedSource (29 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/main.go:27 — github.com/liangyt123/stepharbor/examples/math-discovery.cli (109 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/math-discovery/main.go:27 — github.com/liangyt123/stepharbor/examples/math-discovery.cli (253 / 100): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/math_service.go:85 — github.com/liangyt123/stepharbor/examples/math-discovery.mathTools.candidate (18 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/math_service.go:158 — github.com/liangyt123/stepharbor/examples/math-discovery.mathTools.execute (38 / 15): AST threshold exceeded; review before splitting
- **nesting** examples/math-discovery/math_service.go:158 — github.com/liangyt123/stepharbor/examples/math-discovery.mathTools.execute (6 / 4): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/math_service.go:375 — github.com/liangyt123/stepharbor/examples/math-discovery.registerMath (19 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/math_service.go:454 — github.com/liangyt123/stepharbor/examples/math-discovery.serveMathCapabilities (25 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/polynomial.go:38 — github.com/liangyt123/stepharbor/examples/math-discovery.inspectPolynomial (16 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/polynomial_search.go:28 — github.com/liangyt123/stepharbor/examples/math-discovery.polynomialCandidates (20 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/proof.go:19 — github.com/liangyt123/stepharbor/examples/math-discovery.goals (25 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/proof.go:237 — github.com/liangyt123/stepharbor/examples/math-discovery.diagnostics (16 / 15): AST threshold exceeded; review before splitting
- **nesting** examples/math-discovery/proof.go:237 — github.com/liangyt123/stepharbor/examples/math-discovery.diagnostics (6 / 4): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/proof.go:292 — github.com/liangyt123/stepharbor/examples/math-discovery.checked (31 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/proof.go:323 — github.com/liangyt123/stepharbor/examples/math-discovery.checkContinuation (22 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/pruning.go:22 — github.com/liangyt123/stepharbor/examples/math-discovery.proofFrontier (21 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/research.go:203 — github.com/liangyt123/stepharbor/examples/math-discovery.verify (23 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/research.go:270 — github.com/liangyt123/stepharbor/examples/math-discovery.generate (67 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/math-discovery/research.go:270 — github.com/liangyt123/stepharbor/examples/math-discovery.generate (210 / 100): AST threshold exceeded; review before splitting
- **complexity** examples/math-discovery/research.go:491 — github.com/liangyt123/stepharbor/examples/math-discovery.run (77 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/math-discovery/research.go:491 — github.com/liangyt123/stepharbor/examples/math-discovery.run (160 / 100): AST threshold exceeded; review before splitting
- **forwarder** examples/model-training/durable_provider.go:33 — github.com/liangyt123/stepharbor/examples/model-training.durableProvider.Inspect (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** examples/model-training/durable_provider.go:39 — github.com/liangyt123/stepharbor/examples/model-training.durableProvider.Cancel (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** examples/model-training/service.go:53 — github.com/liangyt123/stepharbor/examples/model-training.openTraining (16 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/multi-agent/service.go:28 — github.com/liangyt123/stepharbor/examples/multi-agent.openService (19 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/postmatch/api.go:54 — github.com/liangyt123/stepharbor/examples/postmatch.newRouter (20 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/postmatch/main.go:32 — github.com/liangyt123/stepharbor/examples/postmatch.run (17 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/postmatch/main.go:32 — github.com/liangyt123/stepharbor/examples/postmatch.run (107 / 100): AST threshold exceeded; review before splitting
- **complexity** examples/postmatch/workflow.go:82 — github.com/liangyt123/stepharbor/examples/postmatch.buildWorkflow (21 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/postmatch/workflow.go:82 — github.com/liangyt123/stepharbor/examples/postmatch.buildWorkflow (128 / 100): AST threshold exceeded; review before splitting
- **complexity** examples/scientific-discovery/research.go:39 — github.com/liangyt123/stepharbor/examples/scientific-discovery.researchStrategy (17 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/scientific-discovery/runner.go:33 — github.com/liangyt123/stepharbor/examples/scientific-discovery.executionService (31 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/scientific-discovery/service.go:32 — github.com/liangyt123/stepharbor/examples/scientific-discovery.openService (36 / 15): AST threshold exceeded; review before splitting
- **function-lines** examples/scientific-discovery/service.go:32 — github.com/liangyt123/stepharbor/examples/scientific-discovery.openService (170 / 100): AST threshold exceeded; review before splitting
- **complexity** examples/scientific-discovery/verification.go:42 — github.com/liangyt123/stepharbor/examples/scientific-discovery.verificationPlan (20 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/self-ci/review.go:103 — github.com/liangyt123/stepharbor/examples/self-ci.snapshotReview (23 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/self-ci/review.go:226 — github.com/liangyt123/stepharbor/examples/self-ci.validateReview (16 / 15): AST threshold exceeded; review before splitting
- **complexity** examples/streaming-etl/pipeline.go:34 — github.com/liangyt123/stepharbor/examples/streaming-etl.runETL (20 / 15): AST threshold exceeded; review before splitting
- **nesting** examples/streaming-etl/pipeline.go:34 — github.com/liangyt123/stepharbor/examples/streaming-etl.runETL (5 / 4): AST threshold exceeded; review before splitting
- **complexity** examples/streaming-etl/service.go:28 — github.com/liangyt123/stepharbor/examples/streaming-etl.openService (17 / 15): AST threshold exceeded; review before splitting
- **forwarder** handle.go:60 — github.com/liangyt123/stepharbor.Bind (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** handle.go:101 — github.com/liangyt123/stepharbor.Handle.JobID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** handle.go:109 — github.com/liangyt123/stepharbor.Handle.Submit (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** internal/faulttest/batch.go:65 — github.com/liangyt123/stepharbor/internal/faulttest.ContinuationStore.SupportsContinuation (1 / 0): Single return of a call; may be a useful semantic facade
- **nesting** internal/scenariotest/profile.go:136 — github.com/liangyt123/stepharbor/internal/scenariotest.startSQLProfile (5 / 4): AST threshold exceeded; review before splitting
- **forwarder** plugins/admission/admission.go:68 — github.com/liangyt123/stepharbor/plugins/admission.Controller.Snapshot (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/artifact/filesystem.go:49 — github.com/liangyt123/stepharbor/plugins/artifact.Filesystem.Put (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/budget/redis/store.go:73 — github.com/liangyt123/stepharbor/plugins/budget/redis.Redis.Create (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/budget/redis/store.go:95 — github.com/liangyt123/stepharbor/plugins/budget/redis.Redis.Reserve (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/budget/redis/store.go:98 — github.com/liangyt123/stepharbor/plugins/budget/redis.Redis.Settle (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/budget/redis/store.go:101 — github.com/liangyt123/stepharbor/plugins/budget/redis.Redis.Release (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/budget/sql/store.go:86 — github.com/liangyt123/stepharbor/plugins/budget/sql.SQL.Reserve (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/budget/sql/store.go:89 — github.com/liangyt123/stepharbor/plugins/budget/sql.SQL.Settle (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/budget/sql/store.go:92 — github.com/liangyt123/stepharbor/plugins/budget/sql.SQL.Release (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/budget/sql/store.go:95 — github.com/liangyt123/stepharbor/plugins/budget/sql.SQL.change (18 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/cache/batch.go:41 — github.com/liangyt123/stepharbor/plugins/cache.BatchReader.GetMany (18 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/cache/readthrough.go:117 — github.com/liangyt123/stepharbor/plugins/cache.Reader.Load (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/cache/readthrough.go:146 — github.com/liangyt123/stepharbor/plugins/cache.Reader.Delete (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/cache/redis/invalidation.go:44 — github.com/liangyt123/stepharbor/plugins/cache/redis.Invalidator.Run (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/cache/ristretto/loader.go:75 — github.com/liangyt123/stepharbor/plugins/cache/ristretto.NewScopedLoader (24 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/cache/ristretto/loader.go:155 — github.com/liangyt123/stepharbor/plugins/cache/ristretto.ScopedLoader.Get (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/cache/ristretto/loader.go:159 — github.com/liangyt123/stepharbor/plugins/cache/ristretto.ScopedLoader.MaxCost (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/cache/ristretto/loader.go:162 — github.com/liangyt123/stepharbor/plugins/cache/ristretto.ScopedLoader.Start (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/cache/ristretto/pool.go:84 — github.com/liangyt123/stepharbor/plugins/cache/ristretto.Namespace.SetWithTTL (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/cache/ristretto/store.go:132 — github.com/liangyt123/stepharbor/plugins/cache/ristretto.Store.Put (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/cache/swr.go:113 — github.com/liangyt123/stepharbor/plugins/cache.NewSWR (24 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/cache/swr.go:232 — github.com/liangyt123/stepharbor/plugins/cache.SWR.Fetch (18 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/codec/record/record.go:139 — github.com/liangyt123/stepharbor/plugins/codec/record.UnmarshalRecord (21 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/codec/record/record.go:199 — github.com/liangyt123/stepharbor/plugins/codec/record.RecordOptions.Unmarshal (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/codec/vector/float32.go:43 — github.com/liangyt123/stepharbor/plugins/codec/vector.EncodeBase64Float32 (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/codec/vector/float32.go:93 — github.com/liangyt123/stepharbor/plugins/codec/vector.DecodeCompactFloat32 (17 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/executor/docker.go:44 — github.com/liangyt123/stepharbor/plugins/executor.NewDocker (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/executor/docker.go:68 — github.com/liangyt123/stepharbor/plugins/executor.Docker.Run (25 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/executor/docker.go:154 — github.com/liangyt123/stepharbor/plugins/executor.DockerExitError.Error (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/executor.go:37 — github.com/liangyt123/stepharbor/plugins/executor.ValidID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/http.go:48 — github.com/liangyt123/stepharbor/plugins/executor.HTTP.Inspect (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/http.go:51 — github.com/liangyt123/stepharbor/plugins/executor.HTTP.Cancel (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/sqlledger/lease.go:19 — github.com/liangyt123/stepharbor/plugins/executor/sqlledger.Ledger.Claim (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/sqlledger/lease.go:25 — github.com/liangyt123/stepharbor/plugins/executor/sqlledger.Ledger.ReclaimRepeatable (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/sqlledger/ledger.go:125 — github.com/liangyt123/stepharbor/plugins/executor/sqlledger.Ledger.Pending (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/sqlledger/ledger.go:130 — github.com/liangyt123/stepharbor/plugins/executor/sqlledger.Ledger.Undelivered (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/executor/sqlledger/runner.go:31 — github.com/liangyt123/stepharbor/plugins/executor/sqlledger.Ledger.Run (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/executor/sqlledger/runner.go:42 — github.com/liangyt123/stepharbor/plugins/executor/sqlledger.Ledger.run (27 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/harness/deepseek/host.go:89 — github.com/liangyt123/stepharbor/plugins/harness/deepseek.open (24 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/harness/harness.go:64 — github.com/liangyt123/stepharbor/plugins/harness.Build (27 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/harness/service.go:163 — github.com/liangyt123/stepharbor/plugins/harness.RunService (23 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/knowledge/sqlite/store.go:52 — github.com/liangyt123/stepharbor/plugins/knowledge/sqlite.Store.Close (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/lean/native.go:124 — github.com/liangyt123/stepharbor/plugins/lean.decodeNativeMessage (24 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/lean/session.go:223 — github.com/liangyt123/stepharbor/plugins/lean.Session.request (17 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/llm/chat.go:23 — github.com/liangyt123/stepharbor/plugins/llm.ChatConfig.Validate (18 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/llm/output.go:23 — github.com/liangyt123/stepharbor/plugins/llm.GenerateJSON (23 / 15): AST threshold exceeded; review before splitting
- **nesting** plugins/llm/output.go:23 — github.com/liangyt123/stepharbor/plugins/llm.GenerateJSON (6 / 4): AST threshold exceeded; review before splitting
- **forwarder** plugins/llm/schema.go:13 — github.com/liangyt123/stepharbor/plugins/llm.Schema (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/llm/schema.go:17 — github.com/liangyt123/stepharbor/plugins/llm.typeSchema (23 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/matching/cosine.go:9 — github.com/liangyt123/stepharbor/plugins/matching.SquaredNorm (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/matching/cosine.go:14 — github.com/liangyt123/stepharbor/plugins/matching.PrepareUnitCosine (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/matching/overlap.go:6 — github.com/liangyt123/stepharbor/plugins/matching.OverlapCount (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/matching/overlap.go:11 — github.com/liangyt123/stepharbor/plugins/matching.MeanTopCosine (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/retrieval/scan.go:61 — github.com/liangyt123/stepharbor/plugins/retrieval.Strategy.TopK (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/retrieval/scan.go:88 — github.com/liangyt123/stepharbor/plugins/retrieval.ScanTopK (35 / 15): AST threshold exceeded; review before splitting
- **function-lines** plugins/retrieval/scan.go:88 — github.com/liangyt123/stepharbor/plugins/retrieval.ScanTopK (115 / 100): AST threshold exceeded; review before splitting
- **nesting** plugins/retrieval/scan.go:88 — github.com/liangyt123/stepharbor/plugins/retrieval.ScanTopK (5 / 4): AST threshold exceeded; review before splitting
- **complexity** plugins/sage/sage.go:63 — github.com/liangyt123/stepharbor/plugins/sage.Request.Validate (23 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/sage/sage.go:113 — github.com/liangyt123/stepharbor/plugins/sage.validateResult (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/search/expansion.go:45 — github.com/liangyt123/stepharbor/plugins/search.ExpansionStage (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/search/iteration.go:53 — github.com/liangyt123/stepharbor/plugins/search.IterationPlan (52 / 15): AST threshold exceeded; review before splitting
- **function-lines** plugins/search/iteration.go:53 — github.com/liangyt123/stepharbor/plugins/search.IterationPlan (140 / 100): AST threshold exceeded; review before splitting
- **complexity** plugins/search/rounds.go:15 — github.com/liangyt123/stepharbor/plugins/search.RoundNodes (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/search/run.go:27 — github.com/liangyt123/stepharbor/plugins/search.RunGraph (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/application/storage.go:25 — github.com/liangyt123/stepharbor/plugins/storage/application.SQLite (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/application/storage.go:36 — github.com/liangyt123/stepharbor/plugins/storage/application.Memory (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/application/storage.go:87 — github.com/liangyt123/stepharbor/plugins/storage/application.SQL (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/application/storage.go:118 — github.com/liangyt123/stepharbor/plugins/storage/application.Redis (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/dagsql/store.go:103 — github.com/liangyt123/stepharbor/plugins/storage/dagsql.Store.Create (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/dagsql/store.go:282 — github.com/liangyt123/stepharbor/plugins/storage/dagsql.Store.finish (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/dagsql/store.go:444 — github.com/liangyt123/stepharbor/plugins/storage/dagsql.workerStore.ReadySignal (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/dagsql/store.go:446 — github.com/liangyt123/stepharbor/plugins/storage/dagsql.workerStore.RenewBatch (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/dagsql/store.go:450 — github.com/liangyt123/stepharbor/plugins/storage/dagsql.workerStore.ReleaseUnstarted (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/dagsql/store.go:454 — github.com/liangyt123/stepharbor/plugins/storage/dagsql.workerStore.OutboxEnabled (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/dagsql/store.go:462 — github.com/liangyt123/stepharbor/plugins/storage/dagsql.Store.Cancel (21 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/advance_batch.go:52 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.advanceChunk (16 / 15): AST threshold exceeded; review before splitting
- **nesting** plugins/storage/gorm/apply_bulk.go:34 — github.com/liangyt123/stepharbor/plugins/storage/gorm.applyBulk (5 / 4): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/batch.go:55 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.ApplyBatch (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/cancel.go:18 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.CancelTask (20 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/complete_batch.go:13 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.CompleteBatchWithEffect (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/renew_batch.go:17 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.RenewBatch (18 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/gorm/store.go:92 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.ReadySignal (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/gorm/store.go:94 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.SubscribeResult (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/gorm/store.go:270 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.Claim (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/store.go:358 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.Apply (40 / 15): AST threshold exceeded; review before splitting
- **function-lines** plugins/storage/gorm/store.go:358 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.Apply (122 / 100): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/store.go:540 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.setFailureState (17 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/store.go:592 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.EmitEvent (22 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/gorm/store.go:690 — github.com/liangyt123/stepharbor/plugins/storage/gorm.Store.ReplayFailed (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/memory/graph.go:203 — github.com/liangyt123/stepharbor/plugins/storage/memory.GraphStore.Seal (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/memory/graph.go:267 — github.com/liangyt123/stepharbor/plugins/storage/memory.GraphStore.finish (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/memory/graph.go:402 — github.com/liangyt123/stepharbor/plugins/storage/memory.graphWorker.ReadySignal (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/memory/graph.go:405 — github.com/liangyt123/stepharbor/plugins/storage/memory.graphWorker.ReleaseUnstarted (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/memory/graph.go:411 — github.com/liangyt123/stepharbor/plugins/storage/memory.graphWorker.Advance (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/memory/join.go:57 — github.com/liangyt123/stepharbor/plugins/storage/memory.JoinStore.Spawn (19 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/memory/join.go:162 — github.com/liangyt123/stepharbor/plugins/storage/memory.JoinStore.terminal (25 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/memory/join.go:267 — github.com/liangyt123/stepharbor/plugins/storage/memory.joinWorker.ReadySignal (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/memory/join.go:308 — github.com/liangyt123/stepharbor/plugins/storage/memory.JoinStore.ReceiptsAfter (18 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/memory/join.go:406 — github.com/liangyt123/stepharbor/plugins/storage/memory.JoinStore.ReleaseGroup (19 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/memory/join.go:470 — github.com/liangyt123/stepharbor/plugins/storage/memory.JoinStore.CancelTree (25 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/memory/join.go:540 — github.com/liangyt123/stepharbor/plugins/storage/memory.joinWorker.ReleaseUnstarted (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/memory/join.go:546 — github.com/liangyt123/stepharbor/plugins/storage/memory.joinWorker.Advance (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/memory/store.go:190 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.ReadySignal (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/memory/store.go:191 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.SubscribeResult (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/memory/store.go:195 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.Claim (18 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/memory/store.go:268 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.ReleaseUnstarted (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/memory/store.go:293 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.apply (17 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/memory/store.go:375 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.Fail (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/memory/store.go:406 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.EmitEvent (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/memory/store.go:546 — github.com/liangyt123/stepharbor/plugins/storage/memory.Store.CancelTask (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/orchestration/batch.go:101 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.SQL.recordTerminals (23 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/orchestration/child_store.go:29 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.ReleaseUnstarted (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/child_store.go:33 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.RedisChildStore.ReleaseUnstarted (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/redis.go:40 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.RedisChildStore.Apply (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/redis.go:43 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.RedisChildStore.Fail (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/redis.go:51 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.Redis.Cancel (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/redis.go:79 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.RedisChildStore.ApplyBatch (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/redis.go:96 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.RedisChildStore.EventWithDeadline (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/orchestration/retention.go:20 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.SQL.ReleaseGroup (25 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/orchestration/sql.go:110 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.SQL.Spawn (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/orchestration/sql.go:262 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.SQL.Cancel (20 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/orchestration/sql.go:358 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.SQL.ReceiptsAfter (19 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/orchestration/sql.go:441 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.SupportsContinuation (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/sql.go:442 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.Advance (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/sql.go:445 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.AdvanceBatch (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/sql.go:448 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.HasReady (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/sql.go:451 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.OutboxEnabled (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/sql.go:452 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.ClaimOutbox (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/sql.go:455 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.ChildStore.AckOutbox (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/tree_cancel.go:135 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.SQL.CancelTree (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/orchestration/tree_cancel.go:143 — github.com/liangyt123/stepharbor/plugins/storage/orchestration.Redis.CancelTree (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/preset/preset.go:28 — github.com/liangyt123/stepharbor/plugins/storage/preset.Memory (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/preset/preset.go:32 — github.com/liangyt123/stepharbor/plugins/storage/preset.SQLite (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/preset/preset.go:36 — github.com/liangyt123/stepharbor/plugins/storage/preset.SQL (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/preset/preset.go:40 — github.com/liangyt123/stepharbor/plugins/storage/preset.Redis (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/redis/dag.go:97 — github.com/liangyt123/stepharbor/plugins/storage/redis.GraphStore.Append (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/redis/dag.go:186 — github.com/liangyt123/stepharbor/plugins/storage/redis.graphWorker.ReadySignal (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/redis/dag.go:188 — github.com/liangyt123/stepharbor/plugins/storage/redis.graphWorker.ReleaseUnstarted (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/redis/dag.go:192 — github.com/liangyt123/stepharbor/plugins/storage/redis.graphWorker.RenewBatch (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/redis/renew_batch.go:18 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.RenewBatch (18 / 15): AST threshold exceeded; review before splitting
- **forwarder** plugins/storage/redis/store.go:196 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.ReadySignal (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/redis/store.go:197 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.SubscribeResult (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** plugins/storage/redis/store.go:479 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.ApplyBatch (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** plugins/storage/redis/store.go:518 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.applyBatch (22 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/redis/store.go:716 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.JoinReceiptsAfter (20 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/redis/tree.go:18 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.TreeGroups (18 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/redis/tree.go:54 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.BeginTreeCancellation (16 / 15): AST threshold exceeded; review before splitting
- **complexity** plugins/storage/redis/tree.go:87 — github.com/liangyt123/stepharbor/plugins/storage/redis.Store.PendingTreeCancellations (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** scope.go:46 — github.com/liangyt123/stepharbor.RunTask (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** scope.go:53 — github.com/liangyt123/stepharbor.RunFlow (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** scope.go:60 — github.com/liangyt123/stepharbor.RunSearch (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** scope.go:68 — github.com/liangyt123/stepharbor.RunTree (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/batch/batch.go:44 — github.com/liangyt123/stepharbor/src/batch.run (38 / 15): AST threshold exceeded; review before splitting
- **function-lines** src/batch/batch.go:44 — github.com/liangyt123/stepharbor/src/batch.run (127 / 100): AST threshold exceeded; review before splitting
- **nesting** src/batch/batch.go:44 — github.com/liangyt123/stepharbor/src/batch.run (5 / 4): AST threshold exceeded; review before splitting
- **forwarder** src/batch/batch.go:174 — github.com/liangyt123/stepharbor/src/batch.Call (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/batch/batch.go:180 — github.com/liangyt123/stepharbor/src/batch.CallMeasured (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/batch/batch.go:184 — github.com/liangyt123/stepharbor/src/batch.submitRequest (23 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/batch/batch.go:257 — github.com/liangyt123/stepharbor/src/batch.CallWithWait (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/batch/processor.go:131 — github.com/liangyt123/stepharbor/src/batch.OpenProcessor (16 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/batch/processor.go:199 — github.com/liangyt123/stepharbor/src/batch.Processor.Submit (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/batch/processor.go:212 — github.com/liangyt123/stepharbor/src/batch.Processor.TrySubmit (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/budget/budget.go:73 — github.com/liangyt123/stepharbor/src/budget.Snapshot.Available (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/budget/budget.go:122 — github.com/liangyt123/stepharbor/src/budget.Mutate (17 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/budget/budget.go:174 — github.com/liangyt123/stepharbor/src/budget.ValidIdentity (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/dag/model/model.go:90 — github.com/liangyt123/stepharbor/src/dag/model.ValidID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/dag/model/model.go:92 — github.com/liangyt123/stepharbor/src/dag/model.JobID (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/dag/model/model.go:103 — github.com/liangyt123/stepharbor/src/dag/model.ValidateNodes (27 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/dag/store.go:24 — github.com/liangyt123/stepharbor/src/dag.ValidID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/dag/store.go:26 — github.com/liangyt123/stepharbor/src/dag.JobID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/dag/store.go:28 — github.com/liangyt123/stepharbor/src/dag.ValidateNodes (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/engine/engine.go:111 — github.com/liangyt123/stepharbor/src/engine.WithManaged (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/engine/engine.go:115 — github.com/liangyt123/stepharbor/src/engine.WithService (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/httpkit/events.go:12 — github.com/liangyt123/stepharbor/src/httpkit.EventHandler (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/httpkit/json_client.go:28 — github.com/liangyt123/stepharbor/src/httpkit.StatusError.Error (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/httpkit/json_client.go:111 — github.com/liangyt123/stepharbor/src/httpkit.JSONClient.CallJSON (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/httpkit/json_client.go:117 — github.com/liangyt123/stepharbor/src/httpkit.JSONClient.CallJSONMethod (20 / 15): AST threshold exceeded; review before splitting
- **complexity** src/lifecycle/group.go:60 — github.com/liangyt123/stepharbor/src/lifecycle.Group.Run (22 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/operation/operation.go:92 — github.com/liangyt123/stepharbor/src/operation.Operation.Execute (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/operation/operation.go:96 — github.com/liangyt123/stepharbor/src/operation.Operation.TryExecute (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/orchestration/group.go:37 — github.com/liangyt123/stepharbor/src/orchestration.Group.ChildID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/orchestration/group.go:165 — github.com/liangyt123/stepharbor/src/orchestration.ValidGroupID (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/queue/effects.go:36 — github.com/liangyt123/stepharbor/src/queue.GroupedEffect.Apply (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/queue/outbox.go:19 — github.com/liangyt123/stepharbor/src/queue.RunOutbox (24 / 15): AST threshold exceeded; review before splitting
- **complexity** src/queue/queue.go:116 — github.com/liangyt123/stepharbor/src/queue.Transition.Validate (27 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/rank/topk.go:11 — github.com/liangyt123/stepharbor/src/rank.ordered.Len (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/rank/topk.go:15 — github.com/liangyt123/stepharbor/src/rank.ordered.Less (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/request_gate.go:54 — github.com/liangyt123/stepharbor/src/scheduler.RequestGate.Active (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/request_gate.go:55 — github.com/liangyt123/stepharbor/src/scheduler.RequestGate.Waiting (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/request_gate.go:56 — github.com/liangyt123/stepharbor/src/scheduler.RequestGate.Rejected (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/resources.go:157 — github.com/liangyt123/stepharbor/src/scheduler.Resources.Reserve (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/resources.go:266 — github.com/liangyt123/stepharbor/src/scheduler.WithScope (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/resources.go:329 — github.com/liangyt123/stepharbor/src/scheduler.Scope.Database (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/resources.go:357 — github.com/liangyt123/stepharbor/src/scheduler.Scope.Network (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/scheduler/resources.go:412 — github.com/liangyt123/stepharbor/src/scheduler.Resources.NetworkSlots (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/search/search.go:101 — github.com/liangyt123/stepharbor/src/search.Build (39 / 15): AST threshold exceeded; review before splitting
- **complexity** src/service/handle.go:14 — github.com/liangyt123/stepharbor/src/service.RegisterHandle (29 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/service/http.go:14 — github.com/liangyt123/stepharbor/src/service.ValidToken (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/service/http.go:16 — github.com/liangyt123/stepharbor/src/service.LoopbackAddress (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/service/http.go:20 — github.com/liangyt123/stepharbor/src/service.NewClient (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/service/registry.go:30 — github.com/liangyt123/stepharbor/src/service.Failure (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/service/registry.go:32 — github.com/liangyt123/stepharbor/src/service.Decode (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/service/registry.go:107 — github.com/liangyt123/stepharbor/src/service.InputError.Error (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/service/registry.go:130 — github.com/liangyt123/stepharbor/src/service.RegisterGraph (41 / 15): AST threshold exceeded; review before splitting
- **function-lines** src/service/registry.go:130 — github.com/liangyt123/stepharbor/src/service.RegisterGraph (109 / 100): AST threshold exceeded; review before splitting
- **complexity** src/service/sealed.go:49 — github.com/liangyt123/stepharbor/src/service.RunSealedGraph (37 / 15): AST threshold exceeded; review before splitting
- **complexity** src/worker/apply_batch.go:109 — github.com/liangyt123/stepharbor/src/worker.applyBatcher.run (53 / 15): AST threshold exceeded; review before splitting
- **function-lines** src/worker/apply_batch.go:109 — github.com/liangyt123/stepharbor/src/worker.applyBatcher.run (183 / 100): AST threshold exceeded; review before splitting
- **nesting** src/worker/apply_batch.go:109 — github.com/liangyt123/stepharbor/src/worker.applyBatcher.run (8 / 4): AST threshold exceeded; review before splitting
- **complexity** src/worker/batch_capacity.go:56 — github.com/liangyt123/stepharbor/src/worker.batchCapacity.observe (24 / 15): AST threshold exceeded; review before splitting
- **complexity** src/worker/performance.go:21 — github.com/liangyt123/stepharbor/src/worker.normalizePersistence (16 / 15): AST threshold exceeded; review before splitting
- **complexity** src/worker/persistence_controller.go:201 — github.com/liangyt123/stepharbor/src/worker.persistencePolicy.record (17 / 15): AST threshold exceeded; review before splitting
- **complexity** src/worker/persistence_controller.go:256 — github.com/liangyt123/stepharbor/src/worker.persistencePolicy.evaluate (17 / 15): AST threshold exceeded; review before splitting
- **complexity** src/worker/worker.go:90 — github.com/liangyt123/stepharbor/src/worker.New (51 / 15): AST threshold exceeded; review before splitting
- **complexity** src/worker/worker.go:195 — github.com/liangyt123/stepharbor/src/worker.Worker.Run (18 / 15): AST threshold exceeded; review before splitting
- **complexity** src/worker/worker.go:270 — github.com/liangyt123/stepharbor/src/worker.Worker.loop (33 / 15): AST threshold exceeded; review before splitting
- **function-lines** src/worker/worker.go:270 — github.com/liangyt123/stepharbor/src/worker.Worker.loop (140 / 100): AST threshold exceeded; review before splitting
- **nesting** src/worker/worker.go:270 — github.com/liangyt123/stepharbor/src/worker.Worker.loop (5 / 4): AST threshold exceeded; review before splitting
- **complexity** src/worker/worker.go:474 — github.com/liangyt123/stepharbor/src/worker.Worker.processStep (53 / 15): AST threshold exceeded; review before splitting
- **function-lines** src/worker/worker.go:474 — github.com/liangyt123/stepharbor/src/worker.Worker.processStep (136 / 100): AST threshold exceeded; review before splitting
- **nesting** src/worker/worker.go:474 — github.com/liangyt123/stepharbor/src/worker.Worker.processStep (5 / 4): AST threshold exceeded; review before splitting
- **forwarder** src/workflow/runtime.go:59 — github.com/liangyt123/stepharbor/src/workflow.Plan.Handler (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/workflow/runtime.go:74 — github.com/liangyt123/stepharbor/src/workflow.Plan.handler (52 / 15): AST threshold exceeded; review before splitting
- **function-lines** src/workflow/runtime.go:74 — github.com/liangyt123/stepharbor/src/workflow.Plan.handler (109 / 100): AST threshold exceeded; review before splitting
- **complexity** src/workflow/runtime.go:218 — github.com/liangyt123/stepharbor/src/workflow.Plan.Run (18 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/workflow/spec.go:86 — github.com/liangyt123/stepharbor/src/workflow.Continue (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/workflow/spec.go:89 — github.com/liangyt123/stepharbor/src/workflow.GoTo (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/workflow/spec.go:92 — github.com/liangyt123/stepharbor/src/workflow.Complete (1 / 0): Single return of a call; may be a useful semantic facade
- **forwarder** src/workflow/spec.go:95 — github.com/liangyt123/stepharbor/src/workflow.Wait (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/workflow/spec.go:189 — github.com/liangyt123/stepharbor/src/workflow.Build (32 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/workflow/spec.go:253 — github.com/liangyt123/stepharbor/src/workflow.Plan.Result (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** src/workflow/spec.go:255 — github.com/liangyt123/stepharbor/src/workflow.Plan.Execute (19 / 15): AST threshold exceeded; review before splitting
- **forwarder** src/workflow/spec.go:300 — github.com/liangyt123/stepharbor/src/workflow.CallbackKey (1 / 0): Single return of a call; may be a useful semantic facade
- **complexity** tools/architecture-audit/main.go:117 — github.com/liangyt123/stepharbor/tools/architecture-audit.scan (48 / 15): AST threshold exceeded; review before splitting
- **function-lines** tools/architecture-audit/main.go:117 — github.com/liangyt123/stepharbor/tools/architecture-audit.scan (126 / 100): AST threshold exceeded; review before splitting
- **nesting** tools/architecture-audit/main.go:117 — github.com/liangyt123/stepharbor/tools/architecture-audit.scan (6 / 4): AST threshold exceeded; review before splitting
