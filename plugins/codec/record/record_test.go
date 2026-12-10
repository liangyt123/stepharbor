package record

import (
	"encoding/binary"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

type checkpoint struct {
	ID     string
	Text   string
	Vector []float32
	Binary []byte
}

func TestRecordRoundTrip(t *testing.T) {
	want := checkpoint{ID: "task", Text: strings.Repeat("workflow state ", 500), Vector: []float32{1, 2, 3}, Binary: []byte{0, 255, 1}}
	for _, encoding := range []Encoding{MessagePack, JSON} {
		for _, compression := range []Compression{None, Zstd, Gzip} {
			record, err := (RecordOptions{Encoding: encoding, Compression: compression}).Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			if Compression(record[5]) != compression {
				t.Fatalf("expected compression %d, got %d", compression, record[5])
			}
			var got checkpoint
			if err := UnmarshalRecord(record, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round trip mismatch: %+v", got)
			}
		}
	}
}

func TestAdaptiveRecord(t *testing.T) {
	small, err := (RecordOptions{}).Marshal("small")
	if err != nil {
		t.Fatal(err)
	}
	if Encoding(small[4]) != MessagePack || Compression(small[5]) != None {
		t.Fatal("small record must use uncompressed MessagePack")
	}
	random := make([]byte, 8192)
	_, _ = rand.New(rand.NewSource(1)).Read(random)
	record, err := (RecordOptions{}).Marshal(random)
	if err != nil {
		t.Fatal(err)
	}
	if Compression(record[5]) != None {
		t.Fatal("incompressible record should remain raw")
	}
	var got []byte
	if err := UnmarshalRecord(record, &got); err != nil || !reflect.DeepEqual(got, random) {
		t.Fatal("binary round trip failed", err)
	}
	var legacy string
	if err := UnmarshalRecord([]byte(`"legacy"`), &legacy); err != nil || legacy != "legacy" {
		t.Fatal("JSON compatibility failed", err)
	}
}

func TestMalformedRecord(t *testing.T) {
	record, err := (RecordOptions{}).Marshal(strings.Repeat("compressible", 500))
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func([]byte){
		func(b []byte) { b[3]++ },
		func(b []byte) { b[4] = 255 },
		func(b []byte) { b[5] = 255 },
		func(b []byte) { binary.BigEndian.PutUint32(b[6:10], maxRecordSize+1) },
		func(b []byte) { binary.BigEndian.PutUint32(b[6:10], 1) },
	} {
		b := append([]byte(nil), record...)
		edit(b)
		var out string
		if UnmarshalRecord(b, &out) == nil {
			t.Fatal("accepted malformed record")
		}
	}
}

func TestMessagePackDecoderPreservesOwnedValues(t *testing.T) {
	opts := RecordOptions{Compression: None}
	want := checkpoint{ID: "original", Text: "initial", Binary: []byte{0, 1, 255}}
	encoded, err := opts.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), encoded...)
	bad[headerSize] = 0xc1
	if err := UnmarshalRecord(bad, new(checkpoint)); err == nil {
		t.Fatal("accepted an invalid MessagePack token")
	}
	for _, size := range []int{32, 200, maxPooledMessagePackBytes + 1} {
		other, err := opts.Marshal(checkpoint{Text: strings.Repeat("q", size), Binary: []byte{2, 3, 4}})
		if err != nil {
			t.Fatal(err)
		}
		var temp checkpoint
		if err := UnmarshalRecord(other, &temp); err != nil || len(temp.Text) != size {
			t.Fatalf("another record of size %d: %v", size, err)
		}
	}
	var decoded checkpoint
	if err := UnmarshalRecord(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	clear(encoded)
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("decoded value did not own its data: %+v", decoded)
	}
}

func BenchmarkRecord(b *testing.B) {
	for _, size := range []int{64, 4096, 65536} {
		name := map[int]string{64: "small", 4096: "medium", 65536: "large"}[size]
		value := checkpoint{ID: "task", Text: strings.Repeat("workflow ", size/9), Vector: make([]float32, size/16)}
		for _, tc := range []struct {
			name string
			opts RecordOptions
		}{
			{"json", RecordOptions{Encoding: JSON, Compression: None}},
			{"msgpack", RecordOptions{Compression: None}},
			{"msgpack-zstd", RecordOptions{}},
			{"msgpack-gzip", RecordOptions{Compression: Gzip}},
		} {
			b.Run(name+"/"+tc.name, func(b *testing.B) {
				record, err := tc.opts.Marshal(value)
				if err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				b.ReportMetric(float64(len(record)), "stored-B")
				for i := 0; i < b.N; i++ {
					encoded, err := tc.opts.Marshal(value)
					if err != nil {
						b.Fatal(err)
					}
					var decoded checkpoint
					if err := UnmarshalRecord(encoded, &decoded); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
