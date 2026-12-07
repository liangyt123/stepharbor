package main

import (
	"reflect"
	"testing"
)

func TestCheckMatrix(t *testing.T) {
	for _, tc := range []struct {
		target string
		names  []string
		tool   string
	}{
		{"go", []string{"vet", "core-tests", "api-tests"}, "go"},
		{"website", []string{"website-static", "website-desktop", "website-mobile390", "website-mobile320"}, "python3"},
	} {
		checks, err := matrix(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, c := range checks {
			names = append(names, c.Name)
			args, ok := commands(c.Name)
			if !ok || len(args) < 2 || args[0] != tc.tool {
				t.Fatalf("invalid command for %s: %v", c.Name, args)
			}
			if tc.target == "website" && !reflect.DeepEqual(args, []string{"python3", "tests/website/check.py", c.Name[len("website-"):]}) {
				t.Fatalf("unexpected website command: %v", args)
			}
		}
		if !reflect.DeepEqual(names, tc.names) {
			t.Fatalf("target %s: got %v, want %v", tc.target, names, tc.names)
		}
	}
	if _, err := matrix("unknown"); err == nil {
		t.Fatal("unknown target accepted")
	}
}
