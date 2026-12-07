# Local website preview / 官网本地预览

From any trusted StepHarbor checkout (including a feature branch or worktree),
run from the repository root with Python 3:

```sh
python3 scripts/preview-website.py
```

- Chinese: http://localhost:8080/zh.html
- English: http://localhost:8080/
- Playground: http://localhost:8080/zh.html#playground
- Plugins: http://localhost:8080/zh.html#plugins

If the default port is already occupied, use:

```sh
python3 scripts/preview-website.py --port 8081
```

The server binds only to IPv4 loopback. Use Ctrl-C to stop it. Refresh the
browser after saving edits; the script serves the checked-out website and
maps plugin-catalog.json directly to plugins/catalog.json. No generated file,
Git worktree change, extra dependencies, Go build, database, Cloudflare
credentials or AI service is required. If a legacy generated catalog is
present, the local route still serves the authoritative source.

To inspect an unmerged PR without switching your current working branch:

```sh
git fetch origin
git worktree add --detach ../stepharbor-preview origin/feat/website-orchestration-labs
cd ../stepharbor-preview
python3 scripts/preview-website.py
```

Replace the branch with the branch you want to preview. For an existing
worktree, update it explicitly after checking for uncommitted changes rather
than creating it again.

The existing [Website workflow](../.github/workflows/website.yml) uses the
same local preview script for Playwright tests and checks that the catalog
response matches the repository source. Only main can publish the production
GitHub Pages site; the deploy job copies the authoritative catalog into the
static artifact. No per-PR public website, remote preview infrastructure,
preview secrets or cleanup jobs are needed.

The playground is a browser simulation, not a running Go runtime or a
measured performance test. See the linked examples for real execution.
