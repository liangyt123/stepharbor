package vector

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	compactDense  = 1
	compactSparse = 2
)

// EncodeFloat32LE serializes IEEE-754 float32 values without changing their
// bit representation.
func EncodeFloat32LE(values []float32) []byte {
	out := make([]byte, 4*len(values))
	for i, value := range values {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(value))
	}
	return out
}

// DecodeFloat32LE decodes a fixed-dimension vector and rejects non-finite
// components. Dimension is explicit so callers own their model schema.
func DecodeFloat32LE(data []byte, dimension int) ([]float32, error) {
	if dimension < 1 || len(data)%4 != 0 || len(data)/4 != dimension {
		return nil, fmt.Errorf("codec: unexpected float32 vector size %d for dimension %d", len(data), dimension)
	}
	values := make([]float32, dimension)
	for i := range values {
		values[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
		if math.IsNaN(float64(values[i])) || math.IsInf(float64(values[i]), 0) {
			return nil, errors.New("codec: non-finite float32 component")
		}
	}
	return values, nil
}

// EncodeBase64Float32 stores a portable textual float32 vector.
func EncodeBase64Float32(values []float32) string {
	return base64.StdEncoding.EncodeToString(EncodeFloat32LE(values))
}

// DecodeBase64Float32 decodes a portable textual float32 vector.
func DecodeBase64Float32(data []byte, dimension int) ([]float32, error) {
	decoded := make([]byte, base64.StdEncoding.DecodedLen(len(data)))
	n, err := base64.StdEncoding.Decode(decoded, data)
	if err != nil {
		return nil, err
	}
	return DecodeFloat32LE(decoded[:n], dimension)
}

// EncodeCompactFloat32 encodes a finite vector using a dense or sparse v1
// representation. Positive zero is implicit in sparse records; all other
// float32 bit patterns are preserved.
func EncodeCompactFloat32(values []float32) ([]byte, error) {
	if len(values) < 1 {
		return nil, errors.New("codec: empty float32 vector")
	}
	maskBytes := (len(values) + 7) / 8
	nonzero := 0
	for _, value := range values {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return nil, errors.New("codec: non-finite float32 component")
		}
		if math.Float32bits(value) != 0 {
			nonzero++
		}
	}
	if maskBytes+4*nonzero >= 4*len(values) {
		return append([]byte{compactDense}, EncodeFloat32LE(values)...), nil
	}
	out := make([]byte, 1+maskBytes, 1+maskBytes+4*nonzero)
	out[0] = compactSparse
	var scratch [4]byte
	for i, value := range values {
		bits := math.Float32bits(value)
		if bits == 0 {
			continue
		}
		out[1+i/8] |= 1 << uint(i%8)
		binary.LittleEndian.PutUint32(scratch[:], bits)
		out = append(out, scratch[:]...)
	}
	return out, nil
}

// DecodeCompactFloat32 validates and decodes a v1 dense or sparse record.
func DecodeCompactFloat32(data []byte, dimension int) ([]float32, error) {
	if dimension < 1 || len(data) == 0 {
		return nil, errors.New("codec: empty or invalid compact float32 vector")
	}
	maskBytes := dimension / 8
	if dimension%8 != 0 {
		maskBytes++
	}
	switch data[0] {
	case compactDense:
		return DecodeFloat32LE(data[1:], dimension)
	case compactSparse:
		if len(data)-1 < maskBytes || (len(data)-1)/4 >= dimension {
			return nil, errors.New("codec: invalid sparse float32 vector length")
		}
		if remainder := dimension % 8; remainder != 0 && data[maskBytes]>>uint(remainder) != 0 {
			return nil, errors.New("codec: nonzero sparse vector padding")
		}
		values := make([]float32, dimension)
		offset := 1 + maskBytes
		for i := range values {
			if data[1+i/8]&(1<<uint(i%8)) == 0 {
				continue
			}
			if len(data)-offset < 4 {
				return nil, errors.New("codec: truncated sparse float32 vector")
			}
			bits := binary.LittleEndian.Uint32(data[offset:])
			value := math.Float32frombits(bits)
			if bits == 0 || math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				return nil, errors.New("codec: invalid sparse float32 component")
			}
			values[i] = value
			offset += 4
		}
		if offset != len(data) {
			return nil, errors.New("codec: trailing sparse float32 vector bytes")
		}
		return values, nil
	default:
		return nil, errors.New("codec: unknown compact float32 vector encoding")
	}
}
