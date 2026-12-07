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
	"reflect"
	"strings"
	"time"
)

//go:embed evidence.py
var evidence string

//go:embed worker.py
var worker string

type Request struct {
	Operation string `schema:"required"`
	Args      []int  `schema:"required"`
}

const Operations = "integer-factor: Args [n], 2<=n<=1000000; cyclic-action: Args [n,k], 2<=n<=4096, 1<=k<n, gcd(n,k)=1; elliptic-double: Args [p,a,b], prime 5<=p<=257, 0<=a,b<p, 4*a^3+27*b^2 nonzero mod p, curve y^2=x^3+a*x+b."

func (r Request) Validate() error {
	gcd := func(a, b int) int {
		for b != 0 {
			a, b = b, a%b
		}
		return a
	}
	switch r.Operation {
	case "integer-factor":
		if len(r.Args) == 1 && r.Args[0] >= 2 && r.Args[0] <= 1000000 {
			return nil
		}
	case "cyclic-action":
		if len(r.Args) == 2 {
			n, k := r.Args[0], r.Args[1]
			if n >= 2 && n <= 4096 && k >= 1 && k < n && gcd(n, k) == 1 {
				return nil
			}
		}
	case "elliptic-double":
		if len(r.Args) == 3 {
			p, a, b := r.Args[0], r.Args[1], r.Args[2]
			if p >= 5 && p <= 257 && a >= 0 && a < p && b >= 0 && b < p && (4*a*a*a+27*b*b)%p != 0 {
				for d := 2; d*d <= p; d++ {
					if p%d == 0 {
						return fmt.Errorf("sage: field must be prime")
					}
				}
				return nil
			}
		}
	}
	return fmt.Errorf("sage: invalid bounded operation")
}

type Result struct {
	Size, Kernel, Image, Order int
	Cycles, Factors            [][2]int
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
	return &Client{path, version, fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\n"+version+"\n"+evidence+"\n"+worker)))}, nil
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
	out, err := command(ctx, c.executable, raw, "-python", "-c", evidence+"\n"+worker)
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
	var shape map[string]json.RawMessage
	if json.Unmarshal(out, &shape) != nil || len(shape) != 6 || result.Cycles == nil || result.Factors == nil {
		return Receipt{}, fmt.Errorf("sage: incomplete result")
	}
	canonical, _ := json.Marshal(result)
	var want, got any
	_ = json.Unmarshal(canonical, &want)
	_ = json.Unmarshal(out, &got)
	if !reflect.DeepEqual(want, got) {
		return Receipt{}, fmt.Errorf("sage: noncanonical result")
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
