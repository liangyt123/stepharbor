package artifact

import (
	"context"
	"encoding/json"
	"io"
)

// ReadJSON reads a single JSON value from a verified immutable artifact.
// The caller selects a size bound appropriate to the domain report.
// Business identity and result validation remain the caller's responsibility.
func ReadJSON[T any](ctx context.Context, store Store, ref Ref, maxBytes int64) (T, error) {
	var zero T
	if ctx == nil || store == nil || maxBytes < 1 || maxBytes > 1<<40 {
		return zero, ErrInvalid
	}
	if err := ref.Validate(); err != nil {
		return zero, err
	}
	if ref.Size > maxBytes {
		return zero, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	reader, err := store.Open(ctx, ref)
	if err != nil {
		return zero, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(contextReader{ctx, reader}, maxBytes+1))
	if err != nil {
		return zero, err
	}
	if int64(len(raw)) > maxBytes {
		return zero, ErrTooLarge
	}
	if int64(len(raw)) != ref.Size {
		return zero, ErrCorrupt
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return zero, err
	}
	return value, nil
}
