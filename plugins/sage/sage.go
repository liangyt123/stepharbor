// Package sage exposes bounded, pure mathematical computations in an
// operator-installed SageMath runtime. It does not execute model-written code.
package sage

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

//go:embed evidence.py
var evidence string

//go:embed worker.py
var worker string

//go:embed catalog.json
var catalogJSON string

type Request struct {
	Operation string `schema:"required"`
	Args      []int  `schema:"required"`
}

// Catalog returns the trusted JSON directory independently of Sage installation.
func Catalog() string { return catalogJSON }

type descriptor struct {
	Description      string
	MinArgs, MaxArgs int
	Bounds           [][2]int
	Rule             string
	Outputs          map[string]string
}

var operations = func() map[string]descriptor {
	var v map[string]descriptor
	if err := json.Unmarshal([]byte(catalogJSON), &v); err != nil {
		panic(err)
	}
	return v
}()

func prime(n int) bool {
	if n < 2 {
		return false
	}
	for d := 2; d*d <= n; d++ {
		if n%d == 0 {
			return false
		}
	}
	return true
}

func (r Request) Validate() error {
	d, ok := operations[r.Operation]
	if !ok || len(r.Args) < d.MinArgs || len(r.Args) > d.MaxArgs {
		return fmt.Errorf("sage: invalid operation or argument count")
	}
	for i, v := range r.Args {
		b := d.Bounds[min(i, len(d.Bounds)-1)]
		if v < b[0] || v > b[1] {
			return fmt.Errorf("sage: argument outside bounds")
		}
	}
	a := r.Args
	valid := false
	switch d.Rule {
	case "":
		valid = true
	case "unit":
		n, k := a[0], a[1]
		x, y := n, k
		for y != 0 {
			x, y = y, x%y
		}
		valid = k < n && x == 1
	case "curve", "curve-point", "curve-division", "curve-fiber":
		p, x, y := a[0], a[1], a[2]
		valid = prime(p) && x < p && y < p && (4*x*x*x+27*y*y)%p != 0
		if valid {
			switch d.Rule {
			case "curve-point":
				u, v := a[3], a[4]
				valid = u < p && v < p && (v*v-u*u*u-x*u-y)%p == 0
			case "curve-division", "curve-fiber":
				valid = a[3] < p
			}
		}
	case "prime":
		valid = prime(a[0])
	case "square":
		valid = len(a) == 1+a[0]*a[0]
	}
	if !valid {
		return fmt.Errorf("sage: operation constraint failed")
	}
	return nil
}

// Result holds operation-specific JSON; adding an operation need not change
// application DTOs. Only declared integer fields and arrays are accepted.
type Result map[string]json.RawMessage

func validateResult(op string, r Result) error {
	d, ok := operations[op]
	if !ok || len(r) != len(d.Outputs) {
		return fmt.Errorf("sage: wrong result shape")
	}
	for key, kind := range d.Outputs {
		raw, ok := r[key]
		if !ok {
			return fmt.Errorf("sage: missing result field %s", key)
		}
		var target any
		switch kind {
		case "int":
			target = new(int64)
		case "ints":
			target = new([]int64)
		case "pairs":
			target = new([][]int64)
		default:
			return fmt.Errorf("sage: unsupported result type")
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, target) != nil {
			return fmt.Errorf("sage: invalid result field %s", key)
		}
		if rows, ok := target.(*[][]int64); ok {
			for _, row := range *rows {
				if len(row) != 2 {
					return fmt.Errorf("sage: invalid pair")
				}
			}
		}
		// Reject null elements, noninteger encodings and malformed pairs.
		canonical, err := json.Marshal(target)
		if err != nil {
			return err
		}
		var compact bytes.Buffer
		if json.Compact(&compact, raw) != nil || !bytes.Equal(canonical, compact.Bytes()) {
			return fmt.Errorf("sage: noncanonical result field %s", key)
		}
	}
	return nil
}

type Receipt struct {
	Request Request
	Result  Result
	Engine  string
}

// Client owns configuration, not a service or scheduler.
type Client struct{ executable, version, identity string }

// Open requires a trusted locally installed executable. No implicit downloads.
func Open(ctx context.Context, executable string) (*Client, error) {
	path, err := exec.LookPath(executable)
	if err != nil {
		return nil, fmt.Errorf("sage executable: %w", err)
	}
	raw, err := command(ctx, path, nil, "--version")
	if err != nil {
		return nil, err
	}
	version := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(version, "SageMath version ") || len(version) > 200 || strings.ContainsAny(version, "\r\n") {
		return nil, fmt.Errorf("sage: unexpected version")
	}
	return &Client{path, version, fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\n"+version+"\n"+catalogJSON+"\n"+evidence+"\n"+worker)))}, nil
}

func (c *Client) Identity() string { return c.identity }

// Run evaluates one allowlisted request. The embedded worker independently
// recomputes its result before returning JSON. No proof/novelty assertion.
func (c *Client) Run(ctx context.Context, r Request) (Receipt, error) {
	if err := r.Validate(); err != nil {
		return Receipt{}, err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return Receipt{}, err
	}
	literal, _ := json.Marshal(catalogJSON)
	out, err := command(ctx, c.executable, raw, "-python", "-c", "import json\nCATALOG = json.loads("+string(literal)+")\n"+evidence+"\n"+worker)
	if err != nil {
		return Receipt{}, err
	}
	var result Result
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&result); err != nil {
		return Receipt{}, fmt.Errorf("sage result: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return Receipt{}, fmt.Errorf("sage: trailing result data")
	}
	if err := validateResult(r.Operation, result); err != nil {
		return Receipt{}, err
	}
	return Receipt{r, result, c.version}, nil
}

// Pure computation can be replayed. The surrounding DAG owns durable execution.
func command(ctx context.Context, path string, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	var stdout, stderr limitedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stdout.overflow || stderr.overflow {
		return nil, fmt.Errorf("sage: output limit exceeded")
	}
	if err != nil {
		return nil, fmt.Errorf("sage: %w: %.512s", err, stderr.buffer.String())
	}
	return stdout.buffer.Bytes(), nil
}

type limitedBuffer struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	room := 65536 - b.buffer.Len()
	if n > room {
		b.overflow = true
		p = p[:room]
	}
	_, _ = b.buffer.Write(p)
	return n, nil
}
