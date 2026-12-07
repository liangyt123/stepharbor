# Website PR previews

The production site remains on GitHub Pages, deployed only from main by
[Website](../.github/workflows/website.yml). PRs do not publish to that
environment or overwrite its artifact.

## Without external credentials

A website-changing PR runs the existing link checks and Playwright tests.
Only after both pass, Website uploads a static artifact named
`website-pr-<number>-<head-sha>` (7-day retention). In the PR's Checks tab,
open the Website run and download its artifact. Extract it and serve the
extracted directory:

```sh
python3 -m http.server 8080
```

Visit http://localhost:8080/zh.html or http://localhost:8080/. The authoritative
plugin catalog is already included. This works for fork PRs too, subject to
GitHub's workflow approval and artifact access rules.

## Enable public per-PR previews (optional)

Use a dedicated Cloudflare Workers account or an appropriately restricted
account. Do not reuse the MCP OAuth gateway or a production Worker name.
The website preview contains only public static files; it is not an MCP
gateway, does not require any LLM key, and does not use Cloudflare Tunnel.

1. In Cloudflare Workers & Pages, enable the account's workers.dev subdomain.
   Record its label (the part before .workers.dev, not a URL) and account ID.
2. Create a dedicated API token scoped to that account with Account Settings
   Read and Workers Scripts Edit. Do not use the global API key or any
   StepHarbor operator token. Consider a dedicated account because creating
   and deleting independent Workers requires account-level script permissions.
3. In GitHub repository Settings → Secrets and variables → Actions, add:
   - Repository secret `WEBSITE_PREVIEW_CF_API_TOKEN`: the dedicated API token.
   - Repository variable `WEBSITE_PREVIEW_CF_ACCOUNT_ID`: the account ID.
   - Repository variable `WEBSITE_PREVIEW_CF_SUBDOMAIN`: the workers.dev label.
   - Repository variable `WEBSITE_PREVIEWS_ENABLED`: `true` (set last).
4. Re-run the full Website workflow for an open, same-repository PR with
   website changes, or push a new commit to it. Fork PRs never run the
   credentialed preview job. Trust contributors who can write branches and
   edit repository workflows; GitHub repository secrets are not a sandbox
   for such contributors.

After the existing checks succeed, the preview job deploys a static-only
Worker named `stepharbor-preview-pr-<number>` using a generated Wrangler
configuration, without production routes or repository-defined Worker code.
For PR 32, the stable URL pattern is:

```text
https://stepharbor-preview-pr-32.<your-subdomain>.workers.dev/
https://stepharbor-preview-pr-32.<your-subdomain>.workers.dev/zh.html
```

The job checks the served build marker against the tested PR head and merge
revision, probes the Chinese page and generated catalog, then publishes the
verified link in the Actions summary, deployment environment and a PR
comment. Each PR has a distinct Worker; a newer commit to the same PR updates
its own stable URL. The preview is public and marked noindex (not access
control). Do not include private data in website assets.

The separate [cleanup workflow](../.github/workflows/website-preview-cleanup.yml)
runs from the trusted base branch on PR close, rechecks closed state, and
deletes only the named preview Worker (not the production site). It uses
the same per-PR concurrency group as the deployment job. It does not check
out or execute PR-controlled code. Cleanup of absent Workers is idempotent.
The cleanup workflow must already exist on the base branch for close events;
until this initial feature PR is merged, verify cleanup manually if needed.
If disabling previews, keep credentials/cleanup enabled until existing
preview Workers have been removed; otherwise delete those named preview
Workers in the Cloudflare dashboard. GitHub may retain historical deployment
records and PR comments after cleanup, but those URLs are no longer live.

## Acceptance and limitations

- Existing Website link validation and mobile/desktop Playwright tests remain
  the gate; the preview artifact is generated from the same tested checkout.
- Actual Cloudflare publication requires account setup and must pass the live
  revision check before claiming a URL is ready. No Cloudflare account or
  production domain is created automatically by this repository.
- PR environments are static demos, not a live StepHarbor runtime, benchmark
  or proof service. No additional Go API or plugin is required.
- Cloudflare plan limits may constrain the number of simultaneously open
  previews; close obsolete PRs and monitor account limits.

References: [Cloudflare Workers static assets](https://developers.cloudflare.com/workers/static-assets/),
[workers.dev routing](https://developers.cloudflare.com/workers/configuration/routing/workers-dev/),
[GitHub deployment environments](https://docs.github.com/en/actions/concepts/workflows-and-actions/deployment-environments).
