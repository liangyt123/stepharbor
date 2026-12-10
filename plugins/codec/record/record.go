package record

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sync"

	"github.com/klauspost/compress/zstd"
	msgpack "github.com/ugorji/go/codec"
)

// Encoding selects the serialization format independently from compression.
type Encoding uint8

const (
	MessagePack Encoding = iota
	JSON
)

// Compression selects a compression algorithm. The zero value is adaptive Zstd.
type Compression uint8

const (
	Zstd Compression = iota
	None
	Gzip
)

// RecordOptions controls new writes; decoding uses the record header, not
// these settings. Zero values select MessagePack + adaptive Zstd.
type RecordOptions struct {
	Encoding         Encoding
	Compression      Compression
	CompressMinBytes int // zero means 1024
}

const (
	headerSize                = 10
	maxRecordSize             = 64 << 20
	defaultThreshold          = 1024
	maxPooledMessagePackBytes = 64 << 10
)

var recordMagic = [4]byte{'S', 'H', 'R', 1}

var msgpackHandle = func() *msgpack.MsgpackHandle {
	h := &msgpack.MsgpackHandle{}
	h.WriteExt = true
	h.MapType = reflect.TypeOf(map[string]any{})
	return h
}()

var msgpackDecoders = sync.Pool{New: func() any {
	return msgpack.NewDecoderBytes(nil, msgpackHandle)
}}

// EncodeAll and DecodeAll support concurrent callers. One shared encoder
// and decoder avoid rebuilding compression tables for every checkpoint.
var sharedEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest),
		zstd.WithEncoderConcurrency(1))
})

var sharedDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderMaxMemory(maxRecordSize), zstd.WithDecodeAllCapLimit(true))
})

func (o RecordOptions) Validate() error {
	if o.Encoding > JSON || o.Compression > Gzip || o.CompressMinBytes < 0 || o.CompressMinBytes > maxRecordSize {
		return errors.New("codec: invalid record options")
	}
	return nil
}

// Marshal writes a versioned binary envelope. Compression is retained only
// when it saves at least one eighth of the original encoded payload.
func (o RecordOptions) Marshal(value any) ([]byte, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	var raw []byte
	var err error
	if o.Encoding == JSON {
		raw, err = json.Marshal(value)
	} else {
		err = msgpack.NewEncoderBytes(&raw, msgpackHandle).Encode(value)
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > maxRecordSize {
		return nil, errors.New("codec: record exceeds size limit")
	}
	algorithm, body := None, raw
	threshold := o.CompressMinBytes
	if threshold == 0 {
		threshold = defaultThreshold
	}
	if o.Compression != None && len(raw) >= threshold {
		var compressed []byte
		switch o.Compression {
		case Zstd:
			enc, err := sharedEncoder()
			if err != nil {
				return nil, err
			}
			compressed = enc.EncodeAll(raw, nil)
		case Gzip:
			var buf bytes.Buffer
			w, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
			if err != nil {
				return nil, err
			}
			if _, err := w.Write(raw); err != nil {
				_ = w.Close()
				return nil, err
			}
			if err := w.Close(); err != nil {
				return nil, err
			}
			compressed = buf.Bytes()
		}
		if len(compressed) <= len(raw)-len(raw)/8 {
			algorithm, body = o.Compression, compressed
		}
	}
	record := make([]byte, headerSize+len(body))
	copy(record, recordMagic[:])
	record[4], record[5] = byte(o.Encoding), byte(algorithm)
	binary.BigEndian.PutUint32(record[6:10], uint32(len(raw)))
	copy(record[headerSize:], body)
	return record, nil
}

// UnmarshalRecord decodes any supported envelope. Bare JSON remains supported
// for callers of the low-level queue contract; new workflow writes use envelopes.
func UnmarshalRecord(record []byte, target any) error {
	if len(record) > maxRecordSize+headerSize {
		return errors.New("codec: record exceeds size limit")
	}
	if !bytes.HasPrefix(record, recordMagic[:3]) {
		return json.Unmarshal(record, target)
	}
	if len(record) < headerSize || !bytes.Equal(record[:4], recordMagic[:]) {
		return errors.New("codec: invalid record header or version")
	}
	encoding, algorithm := Encoding(record[4]), Compression(record[5])
	size := int(binary.BigEndian.Uint32(record[6:10]))
	if encoding > JSON || algorithm > Gzip || size < 0 || size > maxRecordSize {
		return errors.New("codec: invalid record format or size")
	}
	body := record[headerSize:]
	var raw []byte
	switch algorithm {
	case None:
		raw = body
	case Zstd:
		dec, err := sharedDecoder()
		if err != nil {
			return err
		}
		raw, err = dec.DecodeAll(body, make([]byte, 0, size))
		if err != nil {
			return fmt.Errorf("codec: zstd: %w", err)
		}
	case Gzip:
		r, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return err
		}
		raw, err = io.ReadAll(io.LimitReader(r, int64(size)+1))
		closeErr := r.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if len(raw) != size {
		return errors.New("codec: record length mismatch")
	}
	if encoding == JSON {
		return json.Unmarshal(raw, target)
	}
	var d *msgpack.Decoder
	pooled := cap(raw) <= maxPooledMessagePackBytes
	if pooled {
		d = msgpackDecoders.Get().(*msgpack.Decoder)
		d.ResetBytes(raw)
	} else {
		d = msgpack.NewDecoderBytes(raw, msgpackHandle)
	}
	if err := d.Decode(target); err != nil {
		return err
	}
	if d.NumBytesRead() != len(raw) {
		return errors.New("codec: trailing MessagePack data")
	}
	if pooled {
		d.ResetBytes(nil)
		msgpackDecoders.Put(d)
	}
	return nil
}

// Unmarshal decodes a record using its own versioned format header.
func (o RecordOptions) Unmarshal(data []byte, target any) error {
	return UnmarshalRecord(data, target)
}
