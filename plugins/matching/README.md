# Matching plugin

`New`, `NewRanker` and `BuildRanker` compose typed recall, coarse ranking and refinement. `Matcher.Match` evaluates them in order; `WorkflowStep` integrates matching into an existing workflow. The caller owns candidate data, scores, filtering, persistence and business policy. Generic ranking/similarity are in `src/rank` and `src/similarity`. See `matcher_test.go` and `example_test.go` for contracts.
