# Architecture audit

Independent Go source audit tool. Run from a module:

    go run ./tools/architecture-audit -root . -output architecture-report

For baseline comparison pass -base /path/to/baseline-checkout. The report
contains package import edges with file/line evidence, fan-in/fan-out, strongly
connected components (SCCs), representative cycle paths, and dependency depth
computed on the SCC-condensed DAG. Tarjan SCC detection, cycle-path recovery,
and DAG depth use linear graph passes; deterministic ordering adds sorting
cost. Packages in one cycle share the
depth of their condensed component.

The function graph resolves direct same-package calls and qualified calls to
packages in the same module. Selector/method calls are emitted separately as
name-based candidates because this source-only analyzer does not perform Go
type checking; a candidate is not proof that the call targets that method.
Function literals have file- and declaration-relative lexical IDs and independent complexity
and nesting findings; enclosing functions do not count their control flow.
Distinct init declarations have file-relative IDs. Unclassified call-like
expressions (including possible conversions and builtins) remain visible as
unresolved evidence rather than being silently discarded. Qualified calls to
external packages are counted but omitted from the internal call graph. The
Markdown report shows bounded call-site samples; the JSON report retains the
complete graph and all candidate evidence.

The scanner excludes generated files, tests, vendor, testdata, hidden
directories, and nested modules. It includes all source build-tag variants,
so package dependency cycles may describe mutually exclusive variants and
remain warnings rather than hard CI failures. Export counts are declarations,
not distinct externally reachable APIs. Forwarders, method candidates, and
complexity thresholds are review evidence, not proof of redundant design.

Use -core-plugin-boundary -gate to reject new core-to-plugin import
violations. Self-CI compares findings against the PR merge base and publishes
JSON and Markdown reports. Thresholds: -complexity 15, -lines 100,
-nesting 4. The implementation uses only the Go standard library.

Baseline comparison preserves finding multiplicity and distinguishes hard violations
from warnings. Identity includes rule, symbol and relative file, not line number;
file moves and inserted/reordered closures may require review. Only new hard
boundary violations fail the gate; metrics and candidate call edges never do.
