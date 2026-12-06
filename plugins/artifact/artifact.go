// Package artifact stores immutable, content-addressed execution outputs.
// Workflow checkpoints should carry Ref values rather than large blobs.
package artifact

import (
	"context"
	"errors"
	"io"
	"regexp"
)

var (
	ErrInvalid  = errors.New("artifact: invalid reference or configuration")
	ErrTooLarge = errors.New("artifact: size limit exceeded")
	ErrCorrupt  = errors.New("artifact: content integrity mismatch")
)

var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type Ref struct {
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type,omitempty"`
}

func (r Ref) Validate() error {
	if !digestPattern.MatchString(r.SHA256) || r.Size < 0 || len(r.MediaType) > 255 {
		return ErrInvalid
	}
	return nil
}

// Store stores immutable blobs. Open verifies the digest and size before
// returning data; the caller is responsible for closing the reader.
type Store interface {
	Put(context.Context, io.Reader, string) (Ref, error)
	Open(context.Context, Ref) (io.ReadCloser, error)
}
