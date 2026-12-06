# Plugins

Plugins are optional, statically imported Go packages that compose the StepHarbor runtime and reusable primitives. They must not introduce a second execution engine. Core packages must not import plugins.

- [Cache](cache/README.md): managed versioned vector caching with shared database admission.

Application code supplies domain data and policy. Plugins own reusable configuration and assembly. The lower-level packages under src remain available for advanced integrations.

- `matching`, `retrieval`, `rank`: typed candidate retrieval, ranking, and matching composition.
- [Executor](executor/README.md) and `artifact`: external execution contracts and immutable artifacts.
