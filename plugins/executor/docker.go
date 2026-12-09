package executor

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const containerLimit = 65536

var imageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var localPipe = regexp.MustCompile(`^npipe:////\./pipe/[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// Docker is a short, synchronous, network-disabled container boundary for a
// trusted, locally prepared image and fixed entrypoint. Only stdin varies
// per invocation. It is not a durable Executor or an arbitrary-code sandbox.
type Docker struct {
	binary, endpoint, image, entrypoint string
	args                                []string
	limits                              DockerLimits
}

// DockerLimits is operator-owned and immutable after construction. It never
// changes the isolation policy. Zero values are not accepted by the explicit constructor.
type DockerLimits struct {
	MemoryMiB, CPUs, PIDs, TmpMiB int
	Timeout                       time.Duration
}

func (l DockerLimits) valid() bool {
	return l.MemoryMiB >= 64 && l.MemoryMiB <= 16384 && l.CPUs >= 1 && l.CPUs <= 8 && l.PIDs >= 16 && l.PIDs <= 512 && l.TmpMiB >= 1 && l.TmpMiB <= 256 && l.Timeout > 0 && l.Timeout <= 5*time.Minute
}

// NewDocker preserves the small default profile. Endpoint accepts an absolute
// Unix socket path, unix:///absolute/path, or a local Windows npipe URL.
func NewDocker(binary, endpoint, image, entrypoint string, args ...string) (*Docker, error) {
	return NewDockerWithLimits(binary, endpoint, image, DockerLimits{MemoryMiB: 256, CPUs: 1, PIDs: 64, TmpMiB: 16, Timeout: 30 * time.Second}, entrypoint, args...)
}

// NewDockerWithLimits selects an operator-controlled local daemon, image and limits.
// It never pulls an image or accepts Docker flags from an invocation.
func NewDockerWithLimits(binary, endpoint, image string, limits DockerLimits, entrypoint string, args ...string) (*Docker, error) {
	if !limits.valid() || !filepath.IsAbs(binary) || !path.IsAbs(entrypoint) || !imageID.MatchString(image) {
		return nil, ErrInvalid
	}
	info, err := os.Stat(binary)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("executor: Docker CLI unavailable")
	}
	host, err := localDockerHost(endpoint)
	if err != nil {
		return nil, err
	}
	return &Docker{binary: binary, endpoint: host, image: image, entrypoint: entrypoint, args: append([]string(nil), args...), limits: limits}, nil
}

// localDockerHost never allows TCP, SSH, remote pipes or implicit contexts.
func localDockerHost(endpoint string) (string, error) {
	if runtime.GOOS == "windows" {
		if !localPipe.MatchString(endpoint) {
			return "", ErrInvalid
		}
		// Named pipes are not Unix socket files. Run checks daemon reachability
		// and Linux isolation support before creating a container.
		return endpoint, nil
	}
	socket := strings.TrimPrefix(endpoint, "unix://")
	if !filepath.IsAbs(socket) || strings.ContainsAny(socket, "?#\x00\r\n") {
		return "", ErrInvalid
	}
	info, err := os.Stat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return "", errors.New("executor: local Docker socket unavailable")
	}
	return "unix://" + socket, nil
}

// Run executes one bounded read-only operation. Cancellation kills the CLI
// and independently requests removal of the entire container. Cleanup
// failure is returned, never hidden by a successful tool result.
func (d *Docker) Run(ctx context.Context, input []byte) (output []byte, err error) {
	if d == nil || d.binary == "" || ctx == nil || len(input) > containerLimit {
		return nil, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, d.limits.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	config, err := os.MkdirTemp("", "stepharbor-docker-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(config)
	// Do not inherit Docker contexts, credential helpers or model environment.
	call := func(ctx context.Context, input []byte, args ...string) ([]byte, error) {
		return d.command(ctx, config, input, args...)
	}
	info, err := call(ctx, nil, "info", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	var daemon struct {
		OSType                                         string
		MemoryLimit, SwapLimit, CpuCfsQuota, PidsLimit bool
		SecurityOptions                                []string
	}
	if json.Unmarshal(info, &daemon) != nil || daemon.OSType != "linux" || !daemon.MemoryLimit || !daemon.SwapLimit || !daemon.CpuCfsQuota || !daemon.PidsLimit {
		return nil, errors.New("executor: required Linux resource limits unavailable")
	}
	seccomp := false
	for _, option := range daemon.SecurityOptions {
		if strings.HasPrefix(option, "name=seccomp,profile=builtin") {
			seccomp = true
		}
	}
	if !seccomp {
		return nil, errors.New("executor: built-in seccomp profile unavailable")
	}
	volumes, err := call(ctx, nil, "image", "inspect", "--format", "{{json .Config.Volumes}}", d.image)
	if err != nil {
		return nil, err
	}
	var mounts map[string]json.RawMessage
	if json.Unmarshal(volumes, &mounts) != nil || len(mounts) != 0 {
		return nil, errors.New("executor: image must not declare writable volumes")
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	name := "stepharbor-sandbox-" + hex.EncodeToString(nonce[:])
	// Register cleanup before create: a lost create response is ambiguous.
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, removeErr := call(cleanup, nil, "container", "rm", "-f", "-v", name); removeErr != nil {
			remaining, listErr := call(cleanup, nil, "container", "ls", "-aq", "--filter", "name=^/"+name+"$")
			if listErr != nil || len(bytes.TrimSpace(remaining)) != 0 {
				err = errors.Join(err, fmt.Errorf("executor: container cleanup unconfirmed (%s)", name))
				output = nil
			}
		}
	}()
	args := []string{"container", "create", "--name", name, "--label", "stepharbor.sandbox=true",
		"--pull", "never", "--network", "none", "--ipc", "none", "--read-only",
		"--tmpfs", fmt.Sprintf("/tmp:rw,noexec,nosuid,nodev,size=%dm,mode=1777", d.limits.TmpMiB),
		"--workdir", "/tmp", "--user", "65532:65532", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges=true", "--pids-limit", fmt.Sprint(d.limits.PIDs),
		"--memory", fmt.Sprintf("%dm", d.limits.MemoryMiB), "--memory-swap", fmt.Sprintf("%dm", d.limits.MemoryMiB), "--cpus", fmt.Sprint(d.limits.CPUs),
		"--ulimit", "nofile=1024:1024", "--init", "--log-driver", "none", "--interactive", "--entrypoint", d.entrypoint, d.image}
	args = append(args, d.args...)
	if _, err = call(ctx, nil, args...); err != nil {
		// Even a successful removal cannot rule out a create still in flight.
		return nil, fmt.Errorf("executor: container creation unconfirmed (%s): %w", name, err)
	}
	return call(ctx, input, "container", "start", "--attach", "--interactive", name)
}

// DockerExitError preserves bounded diagnostics from a failed start/attach.
// Callers must not expose them as trusted evidence or instructions.
type DockerExitError struct {
	Code   int
	Output string
}

func (e *DockerExitError) Error() string {
	return fmt.Sprintf("executor: container start/attach failed (exit %d)", e.Code)
}

func (d *Docker) command(ctx context.Context, config string, input []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, d.binary, append([]string{"--config", config, "--host", d.endpoint}, args...)...)
	cmd.Env = []string{"HOME=" + config}
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	var out, diagnostics containerBuffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if out.overflow || diagnostics.overflow {
		return nil, errors.New("executor: container output exceeds limit")
	}
	if err != nil {
		var exit *exec.ExitError
		if len(args) >= 2 && args[0] == "container" && args[1] == "start" && errors.As(err, &exit) {
			return nil, &DockerExitError{Code: exit.ExitCode(), Output: out.buffer.String() + diagnostics.buffer.String()}
		}
		return nil, fmt.Errorf("executor: Docker command failed: %w", err)
	}
	return out.buffer.Bytes(), nil
}

type containerBuffer struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *containerBuffer) Write(p []byte) (int, error) {
	n := len(p)
	room := containerLimit - b.buffer.Len()
	if len(p) > room {
		b.overflow = true
		p = p[:room]
	}
	_, _ = b.buffer.Write(p)
	return n, nil
}
