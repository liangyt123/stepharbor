// Package jsoncheck shares single-value JSON framing checks without owning
// HTTP status codes, wire protocol errors or model output policy.
package jsoncheck

import (
	"encoding/json"
	"errors"
)

// ErrTrailingValue means a second complete JSON value followed the first.
var ErrTrailingValue = errors.New("unexpected trailing JSON value")

// DecodeOne decodes the requested value and checks the remaining input.
// A first-value error is returned separately. On a successful first decode,
// trailing is io.EOF for a complete input, ErrTrailingValue for another valid
// value, or the actual reader/syntax error. Decoder settings belong to callers.
func DecodeOne(decoder *json.Decoder, target any) (first, trailing error) {
	if err := decoder.Decode(target); err != nil {
		return err, nil
	}
	if err := decoder.Decode(new(any)); err != nil {
		return nil, err
	}
	return nil, ErrTrailingValue
}
