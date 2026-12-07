//go:build !linux

package lean

import "os/exec"

// Other platforms retain the standard CommandContext cancellation behavior.
func configureProjectProcess(_ *exec.Cmd) {}
