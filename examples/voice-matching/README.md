# voice-matching

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-voice-matching.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example voice-matching`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

Read-only candidate selection with mutual language compatibility and both blocking lists. No exclusive matching reservation or actual voice call.

```sh
go run ./examples/voice-matching
curl -fsS 'http://127.0.0.1:8104/matches/Lin'
go test ./examples/voice-matching
```

Data directory: `VOICE_MATCH_DIR`.
