package executor_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/executor"
)

func TestDockerRejectsInvalid(t *testing.T) {
	if _, err := executor.NewDocker("docker", "/var/run/docker.sock", "node:24", "/bin/sh"); err == nil {
		t.Fatal("accepted unpinned image or relative CLI")
	}
	var d *executor.Docker
	if _, err := d.Run(context.Background(), nil); err == nil {
		t.Fatal("accepted nil sandbox")
	}
}

func TestDockerIsolation(t *testing.T) {
	image := os.Getenv("STEPHARBOR_SANDBOX_IMAGE")
	if image == "" {
		t.Skip("requires prepared Docker test image")
	}
	binary, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	const socket = "/var/run/docker.sock"
	t.Setenv("STEPHARBOR_SANDBOX_SECRET", "not-forwarded")
	makeRunner := func(code string) *executor.Docker {
		t.Helper()
		d, err := executor.NewDocker(binary, socket, image, "/usr/local/bin/node", "-e", code)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	list := func() string {
		t.Helper()
		out, err := exec.Command(binary, "--host", "unix://"+socket, "container", "ls", "-aq", "--filter", "label=stepharbor.sandbox=true").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	before := list()
	d := makeRunner(`const fs=require('node:fs'),assert=require('node:assert/strict');
assert.equal(process.getuid(),65532);
assert.equal(process.env.STEPHARBOR_SANDBOX_SECRET,undefined);
assert(!fs.existsSync('/var/run/docker.sock'));
assert.throws(()=>fs.writeFileSync('/root-write','x'));
fs.writeFileSync('/tmp/allowed','x');
assert.deepEqual(fs.readdirSync('/sys/class/net'),['lo']);
const status=fs.readFileSync('/proc/self/status','utf8');
assert.match(status,/CapEff:\s+0000000000000000/);
assert.match(status,/NoNewPrivs:\s+1/);
assert.match(status,/Seccomp:\s+2/);
assert.equal(fs.readFileSync('/sys/fs/cgroup/memory.max','utf8').trim(),'268435456');
assert.equal(fs.readFileSync('/sys/fs/cgroup/pids.max','utf8').trim(),'64');
const cpu=fs.readFileSync('/sys/fs/cgroup/cpu.max','utf8').trim().split(/\s+/).map(Number);
assert.equal(cpu[0]/cpu[1],1);
process.stdin.pipe(process.stdout);`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := d.Run(ctx, []byte("isolated"))
	if err != nil || string(out) != "isolated" {
		t.Fatalf("sandbox probe: %q %v", out, err)
	}
	// The child process shares the container PID namespace. Removal must
	// remove the container, not merely terminate the Docker CLI.
	slow := makeRunner(`require('node:child_process').spawn(process.execPath,['-e','setInterval(()=>{},1000)']);setInterval(()=>{},1000)`)
	short, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if _, err := slow.Run(short, nil); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "cleanup unconfirmed") {
		t.Fatalf("timeout/cleanup: %v", err)
	}
	if _, err := makeRunner("process.exit(7)").Run(ctx, nil); err == nil {
		t.Fatal("failed tool reported success")
	}
	if after := list(); after != before {
		t.Fatalf("container leak: before=%q after=%q", before, after)
	}
	t.Log("DOCKER_ISOLATION passed")
}
