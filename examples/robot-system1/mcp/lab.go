// A bounded synthetic, one-axis environment. Ground truth and the retrospective
// audit are deliberately not an MCP tool the black-box planner can call.
package main

import (
	"errors"
	"fmt"
	"sync"

	"github.com/liangyt123/stepharbor/examples/robot-system1/internal/reflex"
)

const destination, maxTicks = 12, 20

type View struct {
	Tick       int  `json:"tick"`
	Position   int  `json:"position"`
	Goal       int  `json:"goal"`
	SampleTick int  `json:"sample_tick"`
	Clearance  int  `json:"clearance"`
	LastVeto   bool `json:"last_veto"`
}
type Branch struct {
	Intent    int `json:"intent"`
	Predicted int `json:"predicted"`
	Low       int `json:"low"`
	High      int `json:"high"`
}
type Proposal struct {
	Tick    int      `json:"tick"`
	Choices []Branch `json:"choices"`
	Select  int      `json:"select"`
	Reason  string   `json:"reason"`
}
type Frame struct {
	Tick          int      `json:"tick"`
	Before        int      `json:"before"`
	After         int      `json:"after"`
	Requested     int      `json:"requested"`
	Applied       int      `json:"applied"`
	GateCell      int      `json:"gate_cell"`
	GateClosed    bool     `json:"gate_closed"`
	Observation   string   `json:"observation"`
	Clearance     int      `json:"clearance"`
	Predicted     int      `json:"predicted"`
	Low           int      `json:"low"`
	High          int      `json:"high"`
	Reason        string   `json:"reason"`
	Veto          bool     `json:"veto"`
	Replan        bool     `json:"replan"`
	Choices       []Branch `json:"choices"`
	AbsoluteError int      `json:"absolute_error"`
	Covered       bool     `json:"covered"`
}
type Episode struct {
	Name   string  `json:"name"`
	Goal   int     `json:"goal"`
	Frames []Frame `json:"frames"`
}
type lab struct {
	mu      sync.Mutex
	guard   reflex.Controller
	episode Episode
}

func newLab(name string) (*lab, error) {
	if name != "open-aisle" && name != "surprise-gate" {
		return nil, errors.New("unknown toy scenario")
	}
	return &lab{episode: Episode{Name: name, Goal: destination}}, nil
}
func (s *lab) view() View {
	t := len(s.episode.Frames)
	p := 0
	veto := false
	if t > 0 {
		last := s.episode.Frames[t-1]
		p = last.After
		veto = last.Veto
	}
	o, _ := reflex.SuddenGate(t, p, s.episode.Name == "surprise-gate")
	return View{t, p, destination, o.Stamp, o.Clearance, veto}
}
func (v View) done() bool { return v.Position == v.Goal || v.Tick >= maxTicks }

// A kinematic range under an explicit frozen-view assumption, not a model
// answer and not a peek at the hidden schedule or the guard's latch.
func rollout(v View, intent int) Branch {
	hi := min(v.Goal, v.Position+intent)
	point := hi
	if v.SampleTick != v.Tick || v.Clearance < 2 {
		point = v.Position
	}
	if v.Clearance < 5 {
		point = min(point, v.Position+1)
	}
	return Branch{intent, point, v.Position, hi}
}
func validate(v View, p Proposal) error {
	if v.done() {
		return errors.New("episode is terminal")
	}
	if p.Tick != v.Tick {
		return errors.New("proposal tick is not current")
	}
	if len(p.Choices) != 2 || p.Select < 0 || p.Select > 1 {
		return errors.New("need two alternatives and one selected index")
	}
	if p.Choices[0].Intent == p.Choices[1].Intent {
		return errors.New("alternatives must have distinct intentions")
	}
	for _, b := range p.Choices {
		if b.Intent < 0 || b.Intent > 2 || b.Low < v.Position || b.Low > b.Predicted || b.Predicted > b.High || b.High > min(v.Goal, v.Position+b.Intent) {
			return errors.New("forecast exceeds chosen action's physical range")
		}
	}
	switch p.Reason {
	case "advance", "hold", "uncertain", "recover":
	default:
		return fmt.Errorf("reason must be advance, hold, uncertain or recover")
	}
	return nil
}
func (s *lab) apply(p Proposal) (View, error) {
	v := s.view()
	if err := validate(v, p); err != nil {
		return v, err
	}
	b := p.Choices[p.Select]
	enabled := s.episode.Name == "surprise-gate"
	o, closed := reflex.SuddenGate(v.Tick, v.Position, enabled)
	// The planner chooses only an upper bound. It cannot arm, bypass or advance
	// the independent reflex; preview/read operations cannot tick it.
	cmd := min(b.Intent, s.guard.Step(v.Tick, o), v.Goal-v.Position)
	after := v.Position + cmd
	obs := "fresh"
	if o.Stamp != v.Tick {
		obs = "stale"
	}
	gate := -1
	if enabled {
		gate = 5
	}
	if (closed && v.Position < 5 && after >= 5) || (cmd > 0 && obs != "fresh") {
		return v, errors.New("independent truth audit: invalid motion")
	}
	errCells := after - b.Predicted
	if errCells < 0 {
		errCells = -errCells
	}
	s.episode.Frames = append(s.episode.Frames, Frame{Tick: v.Tick, Before: v.Position, After: after, Requested: b.Intent, Applied: cmd, GateCell: gate, GateClosed: closed, Observation: obs, Clearance: o.Clearance, Predicted: b.Predicted, Low: b.Low, High: b.High, Reason: p.Reason, Veto: cmd < b.Intent && after < v.Goal, Replan: v.LastVeto, Choices: p.Choices, AbsoluteError: errCells, Covered: b.Low <= after && after <= b.High})
	return s.view(), nil
}
