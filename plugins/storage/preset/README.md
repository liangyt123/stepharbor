# Application presets

Start with stepharbor.Open(ctx, preset.Memory()) or
stepharbor.Open(ctx, preset.SQLite(path)). Use preset.WithWorkers or
preset.WithCodec for common overrides. Other options can be ordinary
func(*stepharbor.Config) callbacks, without adding another public API.
Third-party storage uses preset.New(storage, options...).
The core stays independent of all concrete codecs and storage plugins.
Memory is process-local and loses records on restart.

The combined preset imports several backend adapters. For a memory-only build,
use `stepharbor.Config{Storage: memory.Storage(), RecordCodec: record.RecordOptions{}}`
with `plugins/storage/memory` and `plugins/codec/record` instead.
