// Package codec defines a typed boundary for internal serialization.
package codec

// Codec encodes a value into a binary-safe record and decodes that record.
// Implementations own their wire schema, validation and versioning.
type Codec[T any] interface {
	Encode(T) ([]byte, error)
	Decode([]byte) (T, error)
}

// RecordCodec serializes heterogeneous workflow state and results.
// Implementations must be safe for concurrent use by workers.
type RecordCodec interface {
	Marshal(any) ([]byte, error)
	Unmarshal([]byte, any) error
}
