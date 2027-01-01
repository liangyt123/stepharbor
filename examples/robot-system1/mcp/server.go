package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Empty struct{}
type Preview struct {
	Tick    int   `json:"tick"`
	Intents []int `json:"intents"`
}
type Compared struct {
	Method  string   `json:"method"`
	Choices []Branch `json:"choices"`
}
type Status struct {
	Tick     int  `json:"tick"`
	Terminal bool `json:"terminal"`
	Arrived  bool `json:"arrived"`
}

func (s *lab) status() Status { v := s.view(); return Status{v.Tick, v.done(), v.Position == v.Goal} }
func server(s *lab) (*mcp.Server, error) {
	// Publish the input contract before the first tool call. Relative position
	// constraints remain server-side because they depend on the current tick.
	proposalSchema, err := jsonschema.For[Proposal](nil)
	if err != nil {
		return nil, err
	}
	zero, one, two := 0.0, 1.0, 2
	sel := proposalSchema.Properties["select"]
	sel.Minimum = &zero
	sel.Maximum = &one
	sel.Description = "Zero-based index of the chosen branch: 0 or 1."
	pair := proposalSchema.Properties["choices"]
	pair.MinItems = &two
	pair.MaxItems = &two
	pair.Description = "Exactly two distinct intents. For each: 0 <= intent <= 2, and position <= low <= predicted <= high <= min(goal, position + intent)."
	proposalSchema.Properties["reason"].Enum = []any{"advance", "hold", "uncertain", "recover"}
	m := mcp.NewServer(&mcp.Implementation{Name: "robot-system1-lab", Version: "1"}, nil)
	mcp.AddTool(m, &mcp.Tool{Name: "cart_observe", Description: "Observe only this cart, current sample stamp and local clearance."}, func(_ context.Context, _ *mcp.CallToolRequest, _ Empty) (*mcp.CallToolResult, View, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return nil, s.view(), nil
	})
	mcp.AddTool(m, &mcp.Tool{Name: "cart_forecast", Description: "Compare two virtual next moves (0, 1 or 2 cells) under a frozen-observation assumption. Read-only; not truth or an LLM output."}, func(_ context.Context, _ *mcp.CallToolRequest, p Preview) (*mcp.CallToolResult, Compared, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		v := s.view()
		if v.done() || v.Tick != p.Tick || len(p.Intents) != 2 || p.Intents[0] == p.Intents[1] {
			return nil, Compared{}, errors.New("need two distinct intents on current open tick")
		}
		out := Compared{Method: "kinematic-frozen-view"}
		for _, i := range p.Intents {
			if i < 0 || i > 2 {
				return nil, Compared{}, errors.New("invalid virtual intent")
			}
			out.Choices = append(out.Choices, rollout(v, i))
		}
		return nil, out, nil
	})
	mcp.AddTool(m, &mcp.Tool{Name: "cart_propose", InputSchema: proposalSchema, Description: "Submit two distinct action-conditioned predictions and choose one virtual intention. Only the independent reflex can advance the simulated cart; current tick may be consumed once."}, func(_ context.Context, _ *mcp.CallToolRequest, p Proposal) (*mcp.CallToolResult, View, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		v, e := s.apply(p)
		return nil, v, e
	})
	mcp.AddTool(m, &mcp.Tool{Name: "cart_status", Description: "Episode status, no future or hidden world state."}, func(_ context.Context, _ *mcp.CallToolRequest, _ Empty) (*mcp.CallToolResult, Status, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return nil, s.status(), nil
	})
	return m, nil
}
func serve(ctx context.Context, name, output string) error {
	s, e := newLab(name)
	if e != nil {
		return e
	}
	m, e := server(s)
	if e != nil {
		return e
	}
	e = m.Run(ctx, &mcp.StdioTransport{MaxLineLength: 8192})
	if e != nil {
		return e
	}
	if output != "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.status().Terminal {
			return fmt.Errorf("no audit for unfinished episode")
		}
		f, e := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		defer f.Close()
		return json.NewEncoder(f).Encode(s.episode)
	}
	return nil
}
