package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

type Filesystem struct {
	root     string
	maxBytes int64
}

var _ Store = (*Filesystem)(nil)

// NewFilesystem uses a trusted private directory on a local filesystem that
// supports hard links and fsync. Do not give untrusted users write access
// to the directory; use an object-store adapter for distributed deployments.
func NewFilesystem(root string, maxBytes int64) (*Filesystem, error) {
	if root == "" || maxBytes < 1 || maxBytes > 1<<40 {
		return nil, ErrInvalid
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(abs, 0700); err != nil {
		return nil, err
	}
	return &Filesystem{abs, maxBytes}, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (s *Filesystem) Put(ctx context.Context, r io.Reader, mediaType string) (Ref, error) {
	if r == nil || len(mediaType) > 255 {
		return Ref{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return Ref{}, err
	}
	f, err := os.CreateTemp(s.root, ".upload-*")
	if err != nil {
		return Ref{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(contextReader{ctx, r}, s.maxBytes+1))
	if err != nil {
		return Ref{}, err
	}
	if n > s.maxBytes {
		return Ref{}, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return Ref{}, err
	}
	ref := Ref{SHA256: hex.EncodeToString(h.Sum(nil)), Size: n, MediaType: mediaType}
	if err := f.Sync(); err != nil {
		return Ref{}, err
	}
	if err := f.Close(); err != nil {
		return Ref{}, err
	}
	// Link atomically publishes a complete file without overwriting an
	// existing digest, including concurrent writers of identical content.
	dest := filepath.Join(s.root, ref.SHA256)
	if err := os.Link(f.Name(), dest); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return Ref{}, err
		}
		existing, err := s.Open(ctx, ref)
		if err != nil {
			return Ref{}, err
		}
		if err := existing.Close(); err != nil {
			return Ref{}, err
		}
	}
	dir, err := os.Open(s.root)
	if err != nil {
		return Ref{}, err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return Ref{}, err
	}
	return ref, nil
}

func (s *Filesystem) Open(ctx context.Context, ref Ref) (io.ReadCloser, error) {
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	if ref.Size > s.maxBytes {
		return nil, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(s.root, ref.SHA256))
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != ref.Size {
		return nil, ErrCorrupt
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(contextReader{ctx, f}, ref.Size+1))
	if err != nil {
		return nil, err
	}
	if n != ref.Size || hex.EncodeToString(h.Sum(nil)) != ref.SHA256 {
		return nil, ErrCorrupt
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ok = true
	return f, nil
}
