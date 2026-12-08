# Knowledge catalog

The knowledge package defines backend-neutral Store and Tx contracts.
The sqlite subpackage is an optional persistent adapter using the unchanged
knowledge_records schema. Typed JSON records, snapshot reads, atomic updates,
first-write-wins and deterministic bounded lookup remain unchanged.
Applications select adapters explicitly. Knowledge records are advisory.
