# room-recommendation

**Generated architecture:** From the repository root run `python3 scripts/generate-example-architecture.py --example room-recommendation`, then open this example's `architecture/architecture.html`. The website's example architecture index publishes the generated report; no hand-maintained diagram.

Read-only recommendations over a seeded SQL catalog, cheap retrieval followed by live-status reranking. No room reservation.

```sh
go run ./examples/room-recommendation
curl -fsS 'http://127.0.0.1:8103/recommendations?language=en&topic=go'
go test ./examples/room-recommendation
```

Data directory: `ROOM_DIR`.
