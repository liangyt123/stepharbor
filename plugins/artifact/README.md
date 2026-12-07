# Artifact plugin

`Ref` identifies immutable content by SHA-256, size and media type. `Store` exposes Put and Open; Open verifies digest and size. See `filesystem.go` and `json.go` for local storage and JSON helpers. Persist references rather than large checkpoint blobs. The caller owns artifact authorization, lifetime and domain evidence validation. See `filesystem_test.go` and `json_test.go` for contracts.
