# Combined application storage factories

SQLite, Memory, SQL and Redis delegate to the backend-owned Storage factories
through CustomStorage. This convenience package intentionally imports multiple
backends. For isolated applications use the direct factories documented in
[Storage adapters](../README.md). The core facade imports no backend. Factories
preserve connection ownership, lazy graph initialization and cleanup. Set
Config.RecordCodec for BindTask, e.g. record.RecordOptions{}.
