# room-recommendation

Read-only recommendations over a seeded SQL catalog, cheap retrieval followed by live-status reranking. No room reservation.

```sh
go run ./examples/room-recommendation
curl -fsS 'http://127.0.0.1:8103/recommendations?language=en&topic=go'
go test ./examples/room-recommendation
```

Data directory: `ROOM_DIR`.
