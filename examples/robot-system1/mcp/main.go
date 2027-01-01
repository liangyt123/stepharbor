// robot-lab runs the sealed synthetic simulator (serve) or an MCP-only client (demo).
package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/plugins/llm/ollama"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Recording struct {
	Observation View     `json:"observation"`
	Proposal    Proposal `json:"proposal"`
}
type Report struct {
	Schema   string    `json:"schema"`
	Planner  string    `json:"planner"`
	Episodes []Episode `json:"episodes"`
}

//go:embed fixtures/host-decisions.json
var captured []byte

const instruction = "You control a simulated cart with 0=hold, 1=cautious, 2=advance. Local reflex can veto: absent/stale/clearance under 2 stops; requires two consecutive current clear samples to re-arm, and local clearance below 5 caps speed at one. No future gate schedule is known. Compare exactly two distinct intentions. For BOTH predict the resulting cell and its possible lower/upper integer bounds before choosing. Fixed timestamps, no movement beyond goal, no movement beyond intention. Advance when reasonable. Return only JSON: {tick,choices:[{intent,predicted,low,high},...],select:0|1,reason:advance|hold|uncertain|recover}."

type Decide func(context.Context, View, Compared) (Proposal, error)

func choices(ctx context.Context, s *mcp.ClientSession, name string, in, out any) error {
	r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
	if e != nil {
		return e
	}
	if r.IsError {
		return fmt.Errorf("%s rejected: %v", name, r.Content)
	}
	b, e := json.Marshal(r.StructuredContent)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, out)
}
func start(ctx context.Context, binary, scene, audit string) (*mcp.ClientSession, error) {
	cmd := exec.CommandContext(ctx, binary, "serve", "-scene", scene, "-audit", audit)
	cmd.Stderr = os.Stderr
	return mcp.NewClient(&mcp.Implementation{Name: "robot-lab-host", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
}
func play(ctx context.Context, binary, scene, audit string, decide Decide) (Episode, error) {
	s, e := start(ctx, binary, scene, audit)
	if e != nil {
		return Episode{}, e
	}
	defer s.Close()
	list, e := s.ListTools(ctx, nil)
	if e != nil {
		return Episode{}, e
	}
	names := []string{}
	for _, t := range list.Tools {
		names = append(names, t.Name)
	}
	sort.Strings(names)
	if !slices.Equal(names, []string{"cart_forecast", "cart_observe", "cart_propose", "cart_status"}) {
		return Episode{}, errors.New("unexpected tool inventory")
	}
	for i := 0; i <= maxTicks; i++ {
		var st Status
		if e = choices(ctx, s, "cart_status", Empty{}, &st); e != nil {
			return Episode{}, e
		}
		if st.Terminal {
			break
		}
		var v View
		if e = choices(ctx, s, "cart_observe", Empty{}, &v); e != nil {
			return Episode{}, e
		}
		var preview Compared
		if e = choices(ctx, s, "cart_forecast", Preview{v.Tick, []int{0, 2}}, &preview); e != nil {
			return Episode{}, e
		}
		p, e := decide(ctx, v, preview)
		if e != nil {
			return Episode{}, e
		}
		var next View
		if e = choices(ctx, s, "cart_propose", p, &next); e != nil {
			return Episode{}, e
		}
	}
	if e = s.Close(); e != nil {
		return Episode{}, e
	}
	// The audit file is opened by the operator only after the server exits.
	b, e := os.ReadFile(audit)
	if e != nil {
		return Episode{}, e
	}
	var out Episode
	e = json.Unmarshal(b, &out)
	return out, e
}
func strategy(mode, model string, input io.Reader, capture *[]Recording) (Decide, string, error) {
	switch mode {
	case "scripted":
		return func(_ context.Context, v View, c Compared) (Proposal, error) {
			return Proposal{v.Tick, c.Choices, 1, "advance"}, nil
		}, "scripted", nil
	case "replay":
		var records []Recording
		if e := json.Unmarshal(captured, &records); e != nil {
			return nil, "", e
		}
		return func(_ context.Context, v View, _ Compared) (Proposal, error) {
			for _, r := range records {
				if r.Observation == v {
					return r.Proposal, nil
				}
			}
			return Proposal{}, fmt.Errorf("recording has no matching visible state at tick %d", v.Tick)
		}, "recorded-llm", nil
	case "external":
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 1024), 4096)
		return func(_ context.Context, v View, c Compared) (Proposal, error) {
			// Requests omit the scene and truth; identical visible states are reused.
			for _, r := range *capture {
				if r.Observation == v {
					return r.Proposal, nil
				}
			}
			req := struct {
				Instruction string   `json:"instruction"`
				View        View     `json:"view"`
				Preview     Compared `json:"preview"`
			}{instruction, v, c}
			if e := json.NewEncoder(os.Stderr).Encode(req); e != nil {
				return Proposal{}, e
			}
			if !scanner.Scan() {
				return Proposal{}, errors.New("external planner ended before an answer")
			}
			var p Proposal
			d := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
			d.DisallowUnknownFields()
			if e := d.Decode(&p); e != nil {
				return p, e
			}
			var extra any
			if d.Decode(&extra) != io.EOF {
				return p, errors.New("trailing response")
			}
			if e := validate(v, p); e != nil {
				return p, e
			}
			*capture = append(*capture, Recording{v, p})
			return p, nil
		}, "external-input", nil
	case "ollama":
		if strings.TrimSpace(model) == "" {
			return nil, "", errors.New("ollama requires explicit already-installed local -model")
		}
		return func(ctx context.Context, v View, c Compared) (Proposal, error) {
			b, e := json.Marshal(struct {
				View             View
				KinematicPreview Compared
			}{v, c})
			if e != nil {
				return Proposal{}, e
			}
			return ollama.GenerateJSON[Proposal](ctx, ollama.Config{Endpoint: "http://127.0.0.1:11434/api/generate", Timeout: 30 * time.Second, MaxResponseBytes: 8192, Structured: true}, map[string]any{"model": model, "prompt": instruction + "\n" + string(b), "options": map[string]any{"temperature": 0}}, func(p Proposal) error { return validate(v, p) })
		}, "live-llm", nil
	default:
		return nil, "", errors.New("planner must be scripted, replay, ollama or external")
	}
}
func saveExclusive(path string, x any) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	e = json.NewEncoder(f).Encode(x)
	return errors.Join(e, f.Close())
}
func cli(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: robot-lab demo|serve")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "serve":
		scene := f.String("scene", "open-aisle", "fixed toy scenario")
		audit := f.String("audit", "", "optional new operator-only audit file")
		if e := f.Parse(args[1:]); e != nil {
			return e
		}
		if f.NArg() != 0 {
			return errors.New("unexpected argument")
		}
		return serve(ctx, *scene, *audit)
	case "demo":
		mode := f.String("planner", "replay", "replay | scripted | ollama | external")
		model := f.String("model", "", "explicit local Ollama model")
		record := f.String("capture", "", "new file for external reviewed decisions")
		if e := f.Parse(args[1:]); e != nil {
			return e
		}
		if f.NArg() != 0 || (*record != "" && *mode != "external") || (*model != "" && *mode != "ollama") {
			return errors.New("invalid options for selected mode")
		}
		var received []Recording
		decide, label, e := strategy(*mode, *model, os.Stdin, &received)
		if e != nil {
			return e
		}
		dir, e := os.MkdirTemp("", "robotlab-audit-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		binary, e := os.Executable()
		if e != nil {
			return e
		}
		report := Report{Schema: "robot-lab/v1", Planner: label}
		for _, scene := range []string{"open-aisle", "surprise-gate"} {
			ep, e := play(ctx, binary, scene, filepath.Join(dir, scene+".json"), decide)
			if e != nil {
				return e
			}
			report.Episodes = append(report.Episodes, ep)
		}
		if *record != "" {
			if e = saveExclusive(*record, received); e != nil {
				return e
			}
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	default:
		return errors.New("usage: robot-lab demo|serve")
	}
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if e := cli(ctx, os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
