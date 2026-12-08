# Combined application presets

The convenience package provides stepharbor.Open(ctx, preset.Memory()) and
stepharbor.Open(ctx, preset.SQLite(path)), plus SQL and Redis options.
Use preset.WithWorkers or preset.WithCodec for common overrides.

For independent applications that require dependency isolation, use
stepharbor.Config directly and select the backend-owned Storage factory
listed in [Storage adapters](../README.md), together with record.RecordOptions{}.
Importing this package (including preset.New) imports all backend adapters.
The core remains independent of concrete codecs and storage plugins.
