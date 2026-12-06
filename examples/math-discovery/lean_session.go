package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Experimental native Lean LSP fast path. A session is confined to one
// theorem run (one DAG worker). Only current-version unsolved-goal
// diagnostics can replace a failed search attempt. Every success still
// requires the standalone Lean process and its transitive axiom check.
const maxLeanRPC = 1 << 20

type leanRPCMessage struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  json.RawMessage
}

type leanDiagnostic struct {
	Severity int
	Message  string
}

type leanPublishedDiagnostics struct {
	URI         string
	Version     *int
	Diagnostics []leanDiagnostic
}

type leanRPCEvent struct {
	message leanRPCMessage
	err     error
}

type leanDiagnosticSession struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	events  chan leanRPCEvent
	done    chan struct{}
	waited  chan struct{}
	dir     string
	uri     string
	version int
	nextID  int
	closed  bool
}

func leanFileURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func readLeanRPC(r *bufio.Reader) (leanRPCMessage, error) {
	var message leanRPCMessage
	length := -1
	for headers := 0; ; headers++ {
		if headers >= 16 {
			return message, fmt.Errorf("too many Lean RPC headers")
		}
		line, err := r.ReadSlice('\n')
		if err != nil {
			return message, err
		}
		header := strings.TrimSpace(string(line))
		if header == "" {
			break
		}
		name, value, ok := strings.Cut(header, ":")
		if ok && strings.EqualFold(name, "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n <= 0 || n > maxLeanRPC || length >= 0 {
				return message, fmt.Errorf("invalid Lean RPC length")
			}
			length = n
		}
	}
	if length < 0 {
		return message, fmt.Errorf("missing Lean RPC length")
	}
	raw := make([]byte, length)
	if _, err := io.ReadFull(r, raw); err != nil {
		return message, err
	}
	return message, json.Unmarshal(raw, &message)
}

func writeLeanRPC(w io.Writer, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(raw) > maxLeanRPC {
		return fmt.Errorf("Lean RPC request too large")
	}
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(raw)); err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

func startLeanDiagnosticSession(ctx context.Context, p *leanProver) *leanDiagnosticSession {
	dir, err := os.MkdirTemp("", "math-lean-session-")
	if err != nil {
		return nil
	}
	path := filepath.Join(dir, "Proof.lean")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		os.RemoveAll(dir)
		return nil
	}
	cmd := exec.CommandContext(ctx, p.lake, "env", "lean", "--server")
	cmd.Dir = p.project
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		os.RemoveAll(dir)
		return nil
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		os.RemoveAll(dir)
		return nil
	}
	s := &leanDiagnosticSession{cmd: cmd, stdin: stdin, stdout: stdout, dir: dir, uri: leanFileURI(path), events: make(chan leanRPCEvent, 16), done: make(chan struct{}), waited: make(chan struct{})}
	go func() {
		defer close(s.waited)
		defer cmd.Wait()
		r := bufio.NewReader(stdout)
		for {
			message, err := readLeanRPC(r)
			select {
			case s.events <- leanRPCEvent{message: message, err: err}:
			case <-s.done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := s.request(initCtx, "initialize", map[string]any{"processId": os.Getpid(), "rootUri": leanFileURI(p.project), "capabilities": map[string]any{}}); err != nil {
		s.close()
		return nil
	}
	if err := s.notify(initCtx, "initialized", map[string]any{}); err != nil {
		s.close()
		return nil
	}
	return s
}

// Closing the pipe allows the watchdog to stop its workers. Kill the
// watchdog if it does not exit promptly. No session survives the run.
func (s *leanDiagnosticSession) close() {
	if s.closed {
		return
	}
	s.closed = true
	close(s.done)
	_ = s.stdin.Close()
	_ = s.stdout.Close()
	select {
	case <-s.waited:
	case <-time.After(time.Second):
		_ = s.cmd.Process.Kill()
		<-s.waited
	}
	_ = os.RemoveAll(s.dir)
}

func (s *leanDiagnosticSession) send(ctx context.Context, value any) error {
	if s.closed {
		return fmt.Errorf("Lean session closed")
	}
	done := make(chan error, 1)
	go func() { done <- writeLeanRPC(s.stdin, value) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		// No later write may reuse this stream after a partial frame.
		s.close()
		return ctx.Err()
	}
}

func (s *leanDiagnosticSession) notify(ctx context.Context, method string, params any) error {
	return s.send(ctx, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (s *leanDiagnosticSession) request(ctx context.Context, method string, params any) (*leanPublishedDiagnostics, error) {
	s.nextID++
	id := s.nextID
	if err := s.send(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	var diagnostics *leanPublishedDiagnostics
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case event := <-s.events:
			if event.err != nil {
				return nil, event.err
			}
			m := event.message
			if m.Method == "textDocument/publishDiagnostics" {
				var candidate leanPublishedDiagnostics
				if json.Unmarshal(m.Params, &candidate) == nil && candidate.URI == s.uri && candidate.Version != nil && *candidate.Version == s.version {
					diagnostics = &candidate
				}
				continue
			}
			// A server request is not a response. Reject unsupported
			// requests and fall back instead of guessing a protocol reply.
			if len(m.ID) > 0 && m.Method != "" {
				return nil, fmt.Errorf("unsupported Lean server request")
			}
			if string(m.ID) == strconv.Itoa(id) {
				if len(m.Error) != 0 && string(m.Error) != "null" {
					return nil, fmt.Errorf("Lean RPC error")
				}
				if len(m.Result) == 0 {
					return nil, fmt.Errorf("missing Lean RPC result")
				}
				return diagnostics, nil
			}
		}
	}
}

func (s *leanDiagnosticSession) diagnostics(ctx context.Context, source string) (*leanPublishedDiagnostics, error) {
	s.version++
	doc := map[string]any{"uri": s.uri, "version": s.version}
	if s.version == 1 {
		doc["languageId"], doc["text"] = "lean", source
		if err := s.notify(ctx, "textDocument/didOpen", map[string]any{"textDocument": doc}); err != nil {
			return nil, err
		}
	} else {
		if err := s.notify(ctx, "textDocument/didChange", map[string]any{"textDocument": doc, "contentChanges": []map[string]string{{"text": source}}}); err != nil {
			return nil, err
		}
	}
	return s.request(ctx, "textDocument/waitForDiagnostics", map[string]any{"uri": s.uri, "version": s.version})
}

func sessionUnsolved(source string, d *leanPublishedDiagnostics) (FormalProof, bool) {
	if d == nil {
		return FormalProof{}, false
	}
	var unsolved string
	for _, diagnostic := range d.Diagnostics {
		if diagnostic.Severity != 1 && diagnostic.Severity != 2 {
			continue
		}
		message := strings.TrimSpace(diagnostic.Message)
		if diagnostic.Severity == 1 && strings.HasPrefix(message, "unsolved goals") && unsolved == "" {
			unsolved = message
			continue
		}
		// Any extra error/warning is ambiguous. The independent CLI
		// is the authority, especially for malformed source.
		return FormalProof{}, false
	}
	goals := remainingLeanGoals(unsolved)
	if len(goals) == 0 || len(unsolved) > 16<<10 {
		return FormalProof{}, false
	}
	return FormalProof{Status: "error", Source: source, SourceSHA256: sourceDigest(source), Backend: "Mathlib-LSP", Diagnostic: unsolved, RemainingGoals: goals, StateDisplayHash: leanStateDisplayHash("error: " + unsolved)}, true
}

func (s *leanDiagnosticSession) failedProof(ctx context.Context, source string) (FormalProof, bool) {
	if s.closed || !strings.HasPrefix(source, "import Mathlib\n") || !strings.HasSuffix(source, "\n#print axioms research_goal\n") {
		return FormalProof{}, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	d, err := s.diagnostics(probeCtx, source)
	if err != nil {
		s.close()
		return FormalProof{}, false
	}
	proof, ok := sessionUnsolved(source, d)
	if !ok {
		return FormalProof{}, false
	}
	// Reuse the same document and imports for the local premise probe.
	// The probe cannot certify a proof or overwrite the original receipt.
	const receipt = "\n#print axioms research_goal\n"
	probe := strings.TrimSuffix(source, receipt) + "\n  find" + receipt
	d, err = s.diagnostics(probeCtx, probe)
	if err != nil {
		s.close()
		return FormalProof{}, false
	}
	if d != nil {
		var messages []string
		for _, diagnostic := range d.Diagnostics {
			if diagnostic.Severity == 3 {
				messages = append(messages, "info: "+diagnostic.Message)
			}
		}
		proof.Premises = parseLeanPremises(strings.Join(messages, "\n"))
	}
	return proof, true
}
