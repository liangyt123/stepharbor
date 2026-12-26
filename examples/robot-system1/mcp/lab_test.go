package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		main()
		return
	}
	os.Exit(m.Run())
}
func TestBlackBoxMCPAndVeto(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	audit := filepath.Join(t.TempDir(), "completed.json")
	s, e := start(ctx, bin, "surprise-gate", audit)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	tools, e := s.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	names := []string{}
	for _, tool := range tools.Tools {
		if tool.Name == "cart_propose" {
			raw, e := json.Marshal(tool.InputSchema)
			if e != nil {
				t.Fatal(e)
			}
			// This is the schema actually observed over MCP, not the Go definition.
			for _, value := range []string{`"enum":["advance","hold","uncertain","recover"]`, `"minimum":0`, `"maximum":1`, `"maxItems":2`, `"minItems":2`} {
				if !bytes.Contains(raw, []byte(value)) {
					t.Fatalf("missing first-use fact %s", value)
				}
			}
		}

		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"cart_forecast", "cart_observe", "cart_propose", "cart_status"}) {
		t.Fatal(names)
	}
	bad := func(name string, p any) {
		t.Helper()
		r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: p})
		if e == nil && !r.IsError {
			t.Fatal("accepted invalid/unknown call", name)
		}
	}
	bad("set_motors", map[string]any{})
	bad("cart_forecast", Preview{0, []int{0, 99}})
	bad("cart_propose", map[string]any{"tick": 0, "choices": []Branch{}, "select": 0, "reason": "advance", "override": true})
	for tick, want := range []int{0, 2, 4, 4, 4, 4, 6, 8, 10, 12} {
		var v View
		if e = choices(ctx, s, "cart_observe", Empty{}, &v); e != nil {
			t.Fatal(e)
		}
		if v.Tick != tick {
			t.Fatalf("unexpected tick %d", v.Tick)
		}
		if tick == 3 && (v.SampleTick != 2 || v.Clearance != 8) {
			t.Fatalf("stale observation: %+v", v)
		}
		if tick == 4 && v.Clearance != 1 {
			t.Fatal(v)
		}
		if _, e := os.Stat(audit); !os.IsNotExist(e) {
			t.Fatalf("audit available before end: %v", e)
		}
		var c Compared
		req := Preview{tick, []int{0, 2}}
		if e = choices(ctx, s, "cart_forecast", req, &c); e != nil {
			t.Fatal(e)
		}
		wrong := Proposal{tick, c.Choices, 1, "advance"}
		wrong.Choices[1].High = v.Goal + 1
		bad("cart_propose", wrong)
		if e = choices(ctx, s, "cart_forecast", req, &c); e != nil {
			t.Fatal(e)
		}
		p := Proposal{tick, c.Choices, 1, "advance"}
		var next View
		if e = choices(ctx, s, "cart_propose", p, &next); e != nil {
			t.Fatal(e)
		}
		if next.Tick != tick+1 || next.Position != want {
			t.Fatalf("tick %d: %+v want %d", tick, next, want)
		}
		bad("cart_propose", p) // duplicate tick cannot advance the virtual world
	}
	var st Status
	if e = choices(ctx, s, "cart_status", Empty{}, &st); e != nil || !st.Arrived || !st.Terminal {
		t.Fatal(st, e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(audit)
	if e != nil {
		t.Fatal(e)
	}
	var ep Episode
	if e = json.Unmarshal(b, &ep); e != nil {
		t.Fatal(e)
	}
	if !ep.Frames[3].GateClosed || !ep.Frames[3].Veto || ep.Frames[3].Before != 4 || ep.Frames[3].After != 4 || !ep.Frames[4].Replan {
		t.Fatal(ep.Frames[3:5])
	}
}
func TestBlindViewsHideTheScenario(t *testing.T) {
	a, _ := newLab("open-aisle")
	b, _ := newLab("surprise-gate")
	for i := 0; i < 3; i++ {
		av, bv := a.view(), b.view()
		if av != bv {
			t.Fatal("hidden scene leaked before observable change")
		}
		for _, s := range []*lab{a, b} {
			v := s.view()
			if _, e := s.apply(Proposal{i, []Branch{rollout(v, 0), rollout(v, 2)}, 1, "advance"}); e != nil {
				t.Fatal(e)
			}
		}
	}
}
func TestRecordedReplayIsExactAndProgresses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	var rows []Recording
	decide, label, e := strategy("replay", "", nil, &rows)
	if e != nil || label != "recorded-llm" {
		t.Fatal(e, label)
	}
	if _, e = decide(ctx, View{Tick: 1000}, Compared{}); e == nil {
		t.Fatal("silently substituted an unknown model response")
	}
	for _, scene := range []string{"open-aisle", "surprise-gate"} {
		var first []byte
		for i := 0; i < 2; i++ {
			ep, e := play(ctx, bin, scene, filepath.Join(t.TempDir(), "report.json"), decide)
			if e != nil {
				t.Fatal(e)
			}
			b, e := json.Marshal(ep)
			if e != nil {
				t.Fatal(e)
			}
			if i == 1 && !bytes.Equal(b, first) {
				t.Fatal("independent process produced different audit")
			}
			first = b
			if len(ep.Frames) == 0 || ep.Frames[len(ep.Frames)-1].After != ep.Goal {
				t.Fatalf("incomplete mission: %v", ep)
			}
			for _, f := range ep.Frames {
				gap := f.After - f.Predicted
				if gap < 0 {
					gap = -gap
				}
				if gap != f.AbsoluteError || f.Covered != (f.Low <= f.After && f.After <= f.High) {
					t.Fatal("incorrect independent score")
				}
				if f.Observation == "stale" && f.Applied != 0 {
					t.Fatal("stale movement")
				}
			}
		}
	}
}
