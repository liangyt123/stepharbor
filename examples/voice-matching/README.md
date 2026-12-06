# voice-matching

Read-only candidate selection with mutual language compatibility and both blocking lists. No exclusive matching reservation or actual voice call.

```sh
go run ./examples/voice-matching
curl -fsS 'http://127.0.0.1:8104/matches/Lin'
go test ./examples/voice-matching
```

Data directory: `VOICE_MATCH_DIR`.
