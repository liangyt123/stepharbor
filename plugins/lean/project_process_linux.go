//go:build linux

package lean

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Lake can launch Lean in a separate process. Cancel the invocation's own
// process group, not just the Lake leader or the enclosing service group.
func configureProjectProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
