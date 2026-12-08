# Architecture audit

Independent, standard-library-only Go source inventory. Run from a module:

    go run ./tools/architecture-audit -root . -output architecture-report

For baseline comparison pass -base /path/to/baseline-checkout. Reports contain
package import edges with file/line evidence, internal fan-in/out and dependency
depth, declaration counts, complexity, nesting, function length and single-call
forwarder candidates. The scan excludes generated files, tests, vendor,
testdata and nested modules; it includes all build-tag variants, so the graph
is not a platform-specific compiler call graph. Export counts are declarations,
not distinct externally reachable APIs. It does not prove generality or
semantic equivalence and does not count actual callers or interface
implementations yet. Review candidates are warnings only.

Use -core-plugin-boundary -gate to reject new core-to-plugin import violations.
Self-CI compares against the PR merge base and publishes JSON and Markdown.
Thresholds: -complexity 15, -lines 100, -nesting 4. No runtime dependencies.
