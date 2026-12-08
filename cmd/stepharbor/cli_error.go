package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
)

// A single machine-readable error envelope for every CLI command. Raw OS
// and subprocess errors remain available in human mode, not JSON output.
type cliFailure struct {
	Schema    int      `json:"schema"`
	Status    string   `json:"status"`
	Code      string   `json:"code"`
	Phase     string   `json:"phase,omitempty"`
	File      string   `json:"file,omitempty"`
	Message   string   `json:"message"`
	Action    string   `json:"action"`
	Retryable bool     `json:"retryable"`
	Completed []string `json:"completed"`
	Pending   []string `json:"pending"`
	cause     error
}

func (e *cliFailure) Error() string {
	return fmt.Sprintf("%s: %s; completed=%v pending=%v; %s (%v)", e.Code, e.Message, e.Completed, e.Pending, e.Action, e.cause)
}

func (e *cliFailure) Unwrap() error { return e.cause }

func emitCLIError(w io.Writer, err error, machine bool) error {
	if !machine {
		_, writeErr := fmt.Fprintln(w, err)
		return writeErr
	}
	var failure *cliFailure
	if !errors.As(err, &failure) {
		failure = &cliFailure{Schema: 1, Status: "failed", Code: "COMMAND_FAILED", Message: "Command failed", Action: "Run without JSON error mode for local details", Completed: []string{}, Pending: []string{}}
	}
	return json.NewEncoder(w).Encode(failure)
}

func guidanceFailure(code, phase, file, message, action string, retryable bool, cause error) *cliFailure {
	return &cliFailure{Schema: 1, Status: "failed", Code: code, Phase: phase, File: file, Message: message, Action: action, Retryable: retryable, Completed: []string{}, Pending: []string{"skill", "agents_navigation"}, cause: cause}
}

func agentsFailure(code, phase, message string, cause error) *cliFailure {
	action := "Inspect AGENTS.md, correct the problem and rerun init; never overwrite team rules"
	if code == "AGENTS_WRITE_FAILED" && errors.Is(cause, fs.ErrPermission) {
		code = "AGENTS_WRITE_DENIED"
	}
	return guidanceFailure(code, phase, "AGENTS.md", message, action, phase == "preflight", cause)
}

func afterSkill(err error) error {
	var failure *cliFailure
	if !errors.As(err, &failure) {
		failure = agentsFailure("AGENTS_WRITE_FAILED", "apply", "Could not install navigation", err)
	}
	result := *failure
	result.Status = "partial"
	result.Completed = []string{"skill"}
	result.Pending = []string{"agents_navigation"}
	return &result
}
