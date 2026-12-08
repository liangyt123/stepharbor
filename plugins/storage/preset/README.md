# Application presets

Start with stepharbor.Open(ctx, preset.Memory()) or
stepharbor.Open(ctx, preset.SQLite(path)). Use preset.WithWorkers or
preset.WithCodec for common overrides. Other options can be ordinary
func(*stepharbor.Config) callbacks, without adding another public API.
Third-party storage uses preset.Custom(storage, options...).
The core stays independent of all concrete codecs and storage plugins.
Memory is process-local and loses records on restart.
