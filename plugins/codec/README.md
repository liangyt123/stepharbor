# Codec adapters

The record adapter implements the existing SHRv1 envelope with JSON or
MessagePack and adaptive Zstd, Gzip or no compression. Bare JSON reads remain
supported. MessagePack reuses decoders for small records and keeps decoded
values independent of the input buffer. Workflow builders explicitly receive
a record codec, and result readers receive its decoder per call. No global
codec registration is used.

The vector adapter provides little-endian Float32, Base64 and compact
dense/sparse encoding. Both existing wire formats are unchanged.
