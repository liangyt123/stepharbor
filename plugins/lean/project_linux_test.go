//go:build linux

package lean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func liveProcess(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	// An orphaned zombie has stopped executing, even if PID 1 has not reaped it.
	_, tail, ok := strings.Cut(string(data), ") ")
	return ok && len(tail) > 0 && tail[0] != 'Z' && tail[0] != 'X'
}

func awaitFixturePID(t *testing.T, path string) int {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 1 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("fixture did not start its child")
	return 0
}

func TestProjectCheckProcessGroup(t *testing.T) {
	dir := t.TempDir()
	lake := filepath.Join(dir, "lake")
	pidFile := filepath.Join(dir, "child.pid")
	// Lake keeps a child running, just like lake env lean. Redirect the child's
	// output so a closed capture pipe cannot be mistaken for child termination.
	script := "#!/bin/sh\nsleep 120 >/dev/null 2>&1 &\nprintf '%s\\n' \"$!\" > child.pid\nwait\n"
	if err := os.WriteFile(lake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p := Project{Dir: dir, Lake: lake}
	for _, name := range []string{"cancel", "restart-cancel", "deadline"} {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(pidFile)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			timeout, want := 10*time.Second, context.Canceled
			if name == "deadline" {
				timeout, want = 2*time.Second, context.DeadlineExceeded
			}
			done := make(chan error, 1)
			go func() {
				_, err := p.Check(ctx, "", timeout)
				done <- err
			}()
			pid := awaitFixturePID(t, pidFile)
			t.Cleanup(func() {
				if liveProcess(pid) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			})
			if !liveProcess(pid) {
				t.Fatal("fixture child not running")
			}
			if name != "deadline" {
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatalf("got %v, want %v", err, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("check did not return")
			}
			for deadline := time.Now().Add(time.Second); liveProcess(pid) && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			if liveProcess(pid) {
				t.Fatalf("Lake child %d survived %s", pid, name)
			}
		})
	}
}

func TestProjectCheckProcessGroupSuccess(t *testing.T) {
	dir := t.TempDir()
	lake := filepath.Join(dir, "lake")
	if err := os.WriteFile(lake, []byte("#!/bin/sh\nprintf 'fixture proof\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	p := Project{Dir: dir, Lake: lake}
	out, err := p.Check(context.Background(), "", 5*time.Second)
	if err != nil || string(out) != "fixture proof\n" {
		t.Fatalf("normal check: %q %v", out, err)
	}
}
