package jsoncheck

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestDecodeOne(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		first     bool
		tail      error
	}{
		{"valid", "{\"N\":1} \n", false, io.EOF},
		{"second", "{\"N\":1} {}", false, ErrTrailingValue},
		{"invalid", "{", true, nil},
		{"unknown", "{\"N\":1,\"Other\":2}", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out struct{ N int }
			decoder := json.NewDecoder(strings.NewReader(tc.raw))
			decoder.DisallowUnknownFields()
			first, tail := DecodeOne(decoder, &out)
			if (first != nil) != tc.first || tail != tc.tail {
				t.Fatalf("first=%v trailing=%v", first, tail)
			}
			if first == nil && out.N != 1 {
				t.Fatal("decoded value lost")
			}
		})
	}
	decoder := json.NewDecoder(strings.NewReader("1 ["))
	var n int
	first, tail := DecodeOne(decoder, &n)
	if first != nil || tail == nil || tail == io.EOF || tail == ErrTrailingValue {
		t.Fatalf("malformed trailing input: %v %v", first, tail)
	}
}
