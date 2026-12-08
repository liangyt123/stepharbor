package httpkit

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/liangyt123/stepharbor/internal/jsoncheck"
)

// WriteJSON writes a JSON response with its status and content type.
func WriteJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// DecodeJSON requires a bounded application/json object with no unknown fields
// and no trailing JSON value. It returns the HTTP status suitable for errors.
func DecodeJSON(w http.ResponseWriter, r *http.Request, limit int64, target any) (int, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return http.StatusUnsupportedMediaType, errors.New("expected application/json")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	first, trailing := jsoncheck.DecodeOne(decoder, target)
	if first != nil {
		return jsonDecodeStatus(first)
	}
	if trailing == jsoncheck.ErrTrailingValue {
		return http.StatusBadRequest, errors.New("expected a single JSON value")
	}
	if !errors.Is(trailing, io.EOF) {
		return jsonDecodeStatus(trailing)
	}
	return 0, nil
}

func jsonDecodeStatus(err error) (int, error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge, err
	}
	return http.StatusBadRequest, err
}
