# room-recommendation

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-room-recommendation.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example room-recommendation`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

Read-only recommendations over a seeded SQL catalog, cheap retrieval followed by live-status reranking. No room reservation.

```sh
go run ./examples/room-recommendation
curl -fsS 'http://127.0.0.1:8103/recommendations?language=en&topic=go'
go test ./examples/room-recommendation
```

Data directory: `ROOM_DIR`.
