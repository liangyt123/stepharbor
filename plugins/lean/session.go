// Package lean provides optional adapters for a prepared local Lean project.
package lean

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

// Session implements a single-document, serial Lean LSP diagnostic client.
// The caller supplies trusted source and owns proof certification. Diagnostic
// responses are not proof receipts. No model output should be executed as code.
const maxLeanRPC = 1 << 20

type leanRPCMessage struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  json.RawMessage
}

type Diagnostic struct {
	Severity int
	Message  string
}

type PublishedDiagnostics struct {
	URI         string
	Version     *int
	Diagnostics []Diagnostic
}

type leanRPCEvent struct {
	message leanRPCMessage
	err     error
}

type Session struct {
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

// OpenSession starts Lean in an existing prepared project. Returns nil when
// the server is unavailable. Use the same session serially; call Close once
// finished. The caller owns the project's toolchain and dependency setup.
func OpenSession(ctx context.Context, project, lake string) *Session {
	dir, err := os.MkdirTemp("", "math-lean-session-")
	if err != nil {
		return nil
	}
	path := filepath.Join(dir, "Proof.lean")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		os.RemoveAll(dir)
		return nil
	}
	cmd := exec.CommandContext(ctx, lake, "env", "lean", "--server")
	configureProjectProcess(cmd)
	cmd.Dir = project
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
	s := &Session{cmd: cmd, stdin: stdin, stdout: stdout, dir: dir, uri: leanFileURI(path), events: make(chan leanRPCEvent, 16), done: make(chan struct{}), waited: make(chan struct{})}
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
	initCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if _, err := s.request(initCtx, "initialize", map[string]any{"processId": os.Getpid(), "rootUri": leanFileURI(project), "capabilities": map[string]any{}}); err != nil {
		s.Close()
		return nil
	}
	if err := s.notify(initCtx, "initialized", map[string]any{}); err != nil {
		s.Close()
		return nil
	}
	return s
}

// Closing the pipe allows the watchdog to stop its workers. Kill the
// watchdog if it does not exit promptly. No session survives the run.
func (s *Session) Close() {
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
		_ = s.cmd.Cancel()
		<-s.waited
	}
	_ = os.RemoveAll(s.dir)
}

func (s *Session) send(ctx context.Context, value any) error {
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
		s.Close()
		return ctx.Err()
	}
}

func (s *Session) notify(ctx context.Context, method string, params any) error {
	return s.send(ctx, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (s *Session) request(ctx context.Context, method string, params any) (*PublishedDiagnostics, error) {
	s.nextID++
	id := s.nextID
	if err := s.send(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	var diagnostics *PublishedDiagnostics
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
				var candidate PublishedDiagnostics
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

// Diagnostics replaces the document and waits for current-version diagnostics.
// A protocol failure closes the session; callers may fall back to another
// verifier. A nil result means no matching diagnostics were received.
func (s *Session) Diagnostics(ctx context.Context, source string) (result *PublishedDiagnostics, err error) {
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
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
