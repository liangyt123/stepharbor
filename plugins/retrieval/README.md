# Retrieval plugin

Use ScanTopK / Strategy for bounded scans and scoring over sharded sources.
For a prepared external vector index, use VectorStore[T] with an existing
httpkit.JSONClient, a collection name and vector dimension:

- Ensure creates a cosine collection if absent.
- Search returns bounded typed payloads in index order.
- Upsert uses caller-owned stable IDs and waits for Qdrant acknowledgement.
- EmbedOllama obtains finite, dimension-checked vectors from an installed
  model; it never installs or downloads weights.

Transport, timeout, resource admission and response bounds are owned by
HTTPKit. CallJSONMethod extends the same bounded JSON transport to REST
GET/PUT with separately encoded query parameters. The application owns
semantic validation, model/collection identity, stable IDs, authorization
and external-effect retry policy. Retrieved payloads are not proof or
trusted evidence. The adapter creates no scheduler or additional durable
state. See examples/math-discovery-temp/vector_memory.go for a real caller.
