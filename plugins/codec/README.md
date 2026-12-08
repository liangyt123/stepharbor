# Codec adapters

The record adapter implements the existing SHRv1 envelope with JSON or
MessagePack and adaptive Zstd, Gzip or no compression. Bare JSON reads remain
supported. Workflow builders explicitly receive a record codec; result readers
receive the plan's decoder per call. No global codec registration is used.

The vector adapter provides little-endian Float32, Base64 and compact
dense/sparse encoding. Both existing wire formats are unchanged.
