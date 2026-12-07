package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestFermatSweep(t *testing.T) {
	s, err := fermatSweep(context.Background(), 2, 2, 2, 5)
	if err != nil || s.Pairs != 25 || s.Solutions != 2 || s.Primitive != 2 {
		t.Fatalf("%+v %v", s, err)
	}
	s, err = fermatSweep(context.Background(), 3, 3, 3, 32)
	if err != nil || s.Pairs != 1024 || s.Solutions != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err = fermatSweep(context.Background(), 2, 2, 2, 1025); err == nil {
		t.Fatal("unbounded sweep accepted")
	}
}

func TestGroundedFermatDoesNotFeedModelNarrative(t *testing.T) {
	c := Config{DB: filepath.Join(t.TempDir(), "fermat.db"), ID: "grounded", Rounds: 2, Workers: 3}
	out, err := explore(context.Background(), c, "探索费马型方程", func(_ context.Context, prompt string) (explorationReply, error) {
		if !strings.Contains(prompt, "Fermat's Last Theorem") || strings.Contains(prompt, "INVENTED_TERM") {
			t.Errorf("ungrounded prompt: %s", prompt)
		}
		if strings.Contains(prompt, "Task: Critically") && !strings.Contains(prompt, "Computed evidence:") {
			t.Error("missing experiment")
		}
		return explorationReply{Text: "INVENTED_TERM"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"r01-experiment", "r02-experiment"} {
		s := out.Values[id].Sweep
		if s == nil || s.Pairs != 65536 {
			t.Fatalf("missing evidence %s %+v", id, s)
		}
	}
}
