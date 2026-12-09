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
renders the same public files as the production builder on every request.
No generated file, Git worktree change, extra dependencies, Go build,
database, Cloudflare credentials or AI service is required.

The bilingual Reference pages derive from `src/capabilities.json`, the exact
plugin catalog, all top-level public Markdown guides in `docs/` and the
StepHarbor entry Skill. A missing translation is labelled and falls back to
the available language. Guide pages display escaped source Markdown, with
links to GitHub for rendered Markdown. Task and Workflow examples use the
actual quickstart Go files; the DAG example uses the public application guide.
Other editorial summaries and fragments remain maintained in the website
source. Do not place private material in the public docs directory.

To generate a static artifact without modifying the checkout:

```sh
python3 scripts/build-website.py --output /tmp/stepharbor-pages
```

The output must be a new directory outside the checkout. Generation is
reproducible for the same source tree, and fails on missing required guides,
invalid paths or missing example slots. No generated files are committed.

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

The [Website workflow](../.github/workflows/website.yml) calls `go run ./examples/self-ci --target website` to orchestrate static checks and three browser profiles. Each browser check reuses the local preview handler on a separate ephemeral port and compares every preview response with the generated static artifact. See [Self-CI setup](../examples/self-ci/README.md) for local test dependencies. Only main can publish the production
GitHub Pages site; the deploy job runs the same builder to generate the
static artifact. Changes to public guides, the Skill, capability indexes,
quickstarts, templates and builder automatically trigger website validation
and deployment on main. No per-PR public website, remote preview infrastructure,
preview secrets or cleanup jobs are needed.

The playground is a browser simulation, not a running Go runtime or a
measured performance test. See the linked examples for real execution.
