package vector

import (
	"math"
	"testing"
)

func TestFloat32CodecsRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name     string
		vector   []float32
		encoding byte
	}{
		{"dense", []float32{-1.5, 2, math.SmallestNonzeroFloat32}, compactDense},
		{"sparse", []float32{0, 0, math.Float32frombits(1 << 31), 0, 0, 0, 0, 0, 3}, compactSparse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packed, err := EncodeCompactFloat32(tc.vector)
			if err != nil || packed[0] != tc.encoding {
				t.Fatalf("encoding = %v, err = %v", packed, err)
			}
			compact, err := DecodeCompactFloat32(packed, len(tc.vector))
			if err != nil {
				t.Fatal(err)
			}
			portable, err := DecodeBase64Float32([]byte(EncodeBase64Float32(tc.vector)), len(tc.vector))
			if err != nil {
				t.Fatal(err)
			}
			for i, want := range tc.vector {
				if math.Float32bits(compact[i]) != math.Float32bits(want) ||
					math.Float32bits(portable[i]) != math.Float32bits(want) {
					t.Fatalf("index %d was changed during encoding", i)
				}
			}
		})
	}
}

func TestFloat32CodecsRejectMalformedDimensionsAndValues(t *testing.T) {
	huge := int(^uint(0)>>1)/2 + 2
	if _, err := DecodeFloat32LE(EncodeFloat32LE([]float32{1}), huge); err == nil {
		t.Fatal("accepted an overflowing vector dimension")
	}
	if _, err := DecodeCompactFloat32([]byte{compactSparse}, int(^uint(0)>>1)); err == nil {
		t.Fatal("accepted a sparse vector without its mask")
	}
	if _, err := DecodeFloat32LE(EncodeFloat32LE([]float32{float32(math.Inf(1))}), 1); err == nil {
		t.Fatal("accepted a non-finite vector")
	}
	for _, malformed := range [][]byte{
		{compactSparse, 1, 0},       // Component truncated.
		{compactSparse, 0, 2, 0, 0}, // Padding in the partial mask byte.
		{compactSparse, 0, 0, 0},    // Trailing bytes after an empty mask.
		{0},                         // Unknown format.
	} {
		if _, err := DecodeCompactFloat32(malformed, 9); err == nil {
			t.Fatalf("accepted malformed vector: %v", malformed)
		}
	}
}
