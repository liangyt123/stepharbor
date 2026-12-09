# voice-matching

**Generated architecture:** From the repository root run `python3 scripts/generate-example-architecture.py --example voice-matching`, then open this example's `architecture/architecture.html`. The website's example architecture index publishes the generated report; no hand-maintained diagram.

Read-only candidate selection with mutual language compatibility and both blocking lists. No exclusive matching reservation or actual voice call.

```sh
go run ./examples/voice-matching
curl -fsS 'http://127.0.0.1:8104/matches/Lin'
go test ./examples/voice-matching
```

Data directory: `VOICE_MATCH_DIR`.
