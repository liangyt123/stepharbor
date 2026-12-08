package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuidancePreflight(t *testing.T) {
	for _, bad := range []string{"directory", "oversize"} {
		root := t.TempDir()
		path := filepath.Join(root, "AGENTS.md")
		if bad == "directory" {
			if err := os.Mkdir(path, 0755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, make([]byte, (4<<20)+1), 0644); err != nil {
			t.Fatal(err)
		}
		var failure *cliFailure
		if err := installGuidance(root, fixture(t)); !errors.As(err, &failure) || failure.Phase != "preflight" || len(failure.Completed) != 0 {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(root, ".agents")); !os.IsNotExist(err) {
			t.Fatal("preflight changed project", err)
		}
	}
}

func TestCLIErrorEnvelope(t *testing.T) {
	failure := afterSkill(agentsFailure("AGENTS_WRITE_FAILED", "apply", "Cannot append", errors.New("private/token")))
	var buf bytes.Buffer
	if err := emitCLIError(&buf, failure, true); err != nil {
		t.Fatal(err)
	}
	var got cliFailure
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil || got.Status != "partial" || got.Code != "AGENTS_WRITE_FAILED" || len(got.Completed) != 1 || got.Completed[0] != "skill" || len(got.Pending) != 1 || got.Pending[0] != "agents_navigation" || got.Retryable || strings.Contains(buf.String(), "private/token") {
		t.Fatal(buf.String(), err)
	}
	buf.Reset()
	if err := emitCLIError(&buf, errors.New("private/token"), true); err != nil || strings.Contains(buf.String(), "private/token") || !strings.Contains(buf.String(), "COMMAND_FAILED") {
		t.Fatal(buf.String(), err)
	}
}
