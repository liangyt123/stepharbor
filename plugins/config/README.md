# Configuration

[简体中文](README.zh-CN.md)

Optional startup-only configuration loader. It does not own the application,
storage, scheduler, hot reload, remote configuration or secret storage.
Use an application-owned struct and map its validated fields to the existing
storage presets and stepharbor.Config. See the actual consumer fixture
[main.go](../../testdata/downstream/main.go).

Use config.Load(path, config.Options[Settings]{...}). Defaults creates a fresh
value, the optional file overlays it, env tags overlay the file, then Validate
checks the final value. An empty path selects environment-only configuration.
Environment nil uses the process environment; a nonnil map is an isolated
snapshot (an empty map disables overrides). Use ordinary json/yaml/env tags.
Do not use envDefault (defaults belong in the factory), env file/unset/expand
options or custom decoding that bypasses field validation. Use a fresh factory
for mutable maps, slices and pointers. The plugin does not mutate global state
with ordinary tags.

Files must be trusted deployment settings, at most 1 MiB, with .json/.yaml/.yml
extension and one document. Unknown struct fields and malformed values are
rejected. YAML duplicate keys are rejected; JSON uses standard Go duplicate
key semantics, so do not use duplicates. Explicit zero/false values are not
replaced by defaults. Error categories identify the failed stage without raw
parser messages or configuration values, including validation failures; do not
log the returned configuration. Inject secrets using the deployment platform
rather than checking them into Git. Domain constraints remain in Validate.

The implementation reuses encoding/json, go.yaml.in/yaml/v3 KnownFields and
caarlos0/env/v11 rather than inventing parsers. The existing goccy/go-yaml
v1.18.0 strict-mode inline-map panic (issue #810) is why the loader uses
the maintained YAML v3 module instead. No new core dependency or runtime
mechanism is introduced. The plugin is experimental pending real consumer CI.
