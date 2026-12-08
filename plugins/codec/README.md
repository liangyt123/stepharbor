# Codec adapters

The vector adapter implements little-endian Float32, Base64, and compact dense/sparse records. Wire formats are unchanged.

The default durable record codec remains in src/codec until workflow and result readers support explicit codec injection.
