// Package config loads application-owned configuration at startup.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/caarlos0/env/v11"
	"go.yaml.in/yaml/v3"
)

var (
	ErrType        = errors.New("config: expected a struct type")
	ErrRead        = errors.New("config: cannot read file or file exceeds 1 MiB")
	ErrDecode      = errors.New("config: invalid file, field or document")
	ErrEnvironment = errors.New("config: invalid environment variables")
	ErrValidation  = errors.New("config: validation failed")
)

const maxFileBytes = 1 << 20

// Options supplies fresh defaults, an optional environment snapshot and domain
// validation. A nil Environment reads the process environment; an empty map
// disables environment overrides. Validation errors must be safe to log.
type Options[T any] struct {
	Defaults    func() T
	Environment map[string]string
	Validate    func(T) error
}

// Load applies defaults, one optional JSON/YAML file, environment tags, then
// validation. T must be an ordinary configuration struct, not a runtime
// object. Use Defaults rather than envDefault tags. Errors never expose raw
// parser diagnostics or a partially loaded configuration.
func Load[T any](path string, opts Options[T]) (T, error) {
	var zero T
	if reflect.TypeFor[T]().Kind() != reflect.Struct {
		return zero, ErrType
	}
	value := zero
	if opts.Defaults != nil {
		value = opts.Defaults()
	}
	if path != "" {
		if err := loadFile(path, &value); err != nil {
			return zero, err
		}
	}
	if err := env.ParseWithOptions(&value, env.Options{Environment: opts.Environment}); err != nil {
		return zero, ErrEnvironment
	}
	if opts.Validate != nil {
		if err := opts.Validate(value); err != nil {
			return zero, ErrValidation
		}
	}
	return value, nil
}

func loadFile[T any](path string, target *T) error {
	f, err := os.Open(path)
	if err != nil {
		return ErrRead
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil || len(data) > maxFileBytes {
		return ErrRead
	}
	var decoder interface{ Decode(any) error }
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		decoder = d
	case ".yaml", ".yml":
		d := yaml.NewDecoder(bytes.NewReader(data))
		d.KnownFields(true)
		decoder = d
	default:
		return ErrDecode
	}
	// A pointer to the initialized value lets either decoder reject a null
	// root, without losing omitted fields populated by Defaults.
	value := target
	if err := decoder.Decode(&value); err != nil || value == nil {
		return ErrDecode
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrDecode
	}
	return nil
}
