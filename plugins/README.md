# Plugins

Plugins are optional, statically imported Go packages that compose the StepHarbor runtime and reusable primitives. They must not introduce a second execution engine. Core packages must not import plugins.

- [Cache](cache/README.md): managed versioned vector caching with shared database admission.

Application code supplies domain data and policy. Plugins own reusable configuration and assembly. The lower-level packages under src remain available for advanced integrations.

- `matching`, `retrieval`: typed candidate retrieval and matching composition. Generic ranking and similarity live in core `src/rank` and `src/similarity`.
- [Executor](executor/README.md) and `artifact`: external execution contracts and immutable artifacts.

- [Optimizer](optimizer/README.md): optional build-time inline policy; Core validates proposals and owns execution.

- [Admission](admission/README.md): shared elastic network lanes and bounded overload feedback for typed operations.
- [Tuning](tuning/README.md): per-role worker persistence profiles using existing ConfigureWorker hooks.
