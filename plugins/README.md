# Plugins

Optional, statically imported Go packages compose StepHarbor runtime primitives; core never imports plugins. See the generated [capability catalog](catalog.json) for all current plugins, nested packages, modules and documentation. The catalog is the discovery index, not a second API specification.

```sh
python3 scripts/plugin_catalog.py --find 'vector retrieval'
```

Each top-level plugin owns a short capability.json and README.md. Add an optional scoped SKILL.md only for complex workflows. Verify the source and tests before using a capability. After changing metadata or package/module/guide paths run `python3 scripts/plugin_catalog.py --write`, review and stage the catalog; the maintenance gate checks the staged tree. See [development guidance](../.agents/skills/stepharbor/references/development.md) for ownership and retirement rules.
