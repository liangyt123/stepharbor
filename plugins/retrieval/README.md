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

## Python source portfolios

Use stepharbor_sources.retrieve with a finite list of primary query callbacks
and secondary provider callbacks. Each returns bounded candidate dictionaries
with a stable source string. Secondary providers also return diagnostics.
Two threads service secondary providers while primary aliases run until the
distinct-source target is met. The target stops further queries and does
not truncate a returned page. Rank primary results before interleaving sources.
The caller owns network timeouts, rate limits, licensed downloads, storage
and approval. Duplicates and excluded sources never count toward the target.

```python
from stepharbor_sources import retrieve
events = []
hits = list(retrieve([lambda: [{"source": "a"}]],
                     [lambda: ([{"source": "b"}], [])], events=events))
```
