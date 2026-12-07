package lean

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/executor"
)

func TestNativeInputBoundary(t *testing.T) {
	for _, in := range []NativeInput{
		{Statement: "True", Operation: "formalize"},
		{Statement: "∀ n : ℕ, n + 0 = n", Operation: "prove", Recipe: "simp"},
		{Statement: "False", Operation: "refute", Recipe: "decide"},
	} {
		if err := in.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range []NativeInput{
		{Statement: "", Operation: "formalize"},
		{Statement: "True\x00", Operation: "formalize"},
		{Statement: strings.Repeat("x", 8193), Operation: "formalize"},
		{Statement: "True", Operation: "prove", Recipe: "combine"},
		{Statement: "True", Operation: "formalize", Recipe: "simp"},
	} {
		if err := in.Validate(); err == nil {
			t.Fatalf("accepted %+v", in)
		}
	}
}

func TestNativeSourceAndReplay(t *testing.T) {
	in := NativeInput{Statement: "True\n#eval \"not a command\"", Operation: "formalize"}
	source, err := nativeSource(in, "search", "")
	if err != nil || !strings.HasSuffix(string(source), `stepharbor_native_probe "True\n#eval \"not a command\""`+"\n") {
		t.Fatalf("source boundary: %v", err)
	}
	in = NativeInput{Statement: "True", Operation: "prove", Recipe: "simp"}
	raw := `STEPHARBOR_NATIVE_CHECK {"Statement":"True","Proof":"True.intro","Axioms":[]}`
	calls := 0
	n := &Native{run: func(_ context.Context, source []byte) ([]byte, error) {
		calls++
		if calls == 2 && !strings.Contains(string(source), `"replay" "True.intro"`) {
			t.Fatal("missing replay")
		}
		return []byte(raw), nil
	}}
	r, err := n.Run(context.Background(), in)
	if err != nil || calls != 2 || r.ProofStatus != "unverified" || r.ReplayStatus != "matched" {
		t.Fatalf("replay: %+v %v", r, err)
	}
	calls = 0
	n.run = func(_ context.Context, _ []byte) ([]byte, error) {
		calls++
		if calls == 2 {
			return []byte(strings.Replace(raw, `"Statement":"True"`, `"Statement":"False"`, 1)), nil
		}
		return []byte(raw), nil
	}
	if _, err := n.Run(context.Background(), in); err == nil {
		t.Fatal("accepted mismatch")
	}
	unknown := `STEPHARBOR_NATIVE_CHECK {"Statement":"False","Status":"unknown"}`
	calls = 0
	n.run = func(context.Context, []byte) ([]byte, error) {
		calls++
		return []byte(unknown), nil
	}
	failed, err := n.Run(context.Background(), NativeInput{Statement: "False", Operation: "prove", Recipe: "simp"})
	if err != nil || calls != 1 || failed.Status != "unknown" || failed.ProofStatus != "unverified" || failed.ReplayStatus != "" || failed.CandidateProofSHA256 != "" {
		t.Fatalf("inconclusive search: %+v %v", failed, err)
	}
	calls = 0
	n.run = func(context.Context, []byte) ([]byte, error) {
		calls++
		if calls == 2 {
			return []byte(`STEPHARBOR_NATIVE_CHECK {"Statement":"True","Status":"unknown"}`), nil
		}
		return []byte(raw), nil
	}
	if _, err := n.Run(context.Background(), in); err == nil {
		t.Fatal("inconclusive replay accepted")
	}
	n.run = func(context.Context, []byte) ([]byte, error) { return nil, errors.New("no Docker") }
	if _, err := n.Run(context.Background(), in); err == nil {
		t.Fatal("runtime failure accepted")
	}
	for _, bad := range []string{"", raw + "\n" + raw, "Probe.lean:1:1: error: " + raw, strings.Replace(raw, `"Axioms":[]`, `"Axioms":["sorryAx"]`, 1), strings.Replace(raw, `"Axioms":[]`, `"Axioms":null`, 1), raw + " {}"} {
		if _, err := decodeNativeMessage([]byte(bad), true); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestNativeExecutorIntegration(t *testing.T) {
	image := os.Getenv("STEPHARBOR_NATIVE_LEAN_IMAGE")
	if image == "" {
		t.Skip("requires prepared Mathlib image")
	}
	n, err := OpenNative(image)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	binary, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	box, err := executor.NewDockerWithLimits(binary, "/var/run/docker.sock", image, executor.DockerLimits{MemoryMiB: 4096, CPUs: 2, PIDs: 128, TmpMiB: 64, Timeout: 90 * time.Second}, "/bin/sh", "-ec", `test "$(id -u)" = 65532; grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status; grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status; grep -Eq '^Seccomp:[[:space:]]+2$' /proc/self/status; test ! -S /var/run/docker.sock; test -z "$(env | grep -iE '^(https?_proxy|all_proxy|API_TOKEN)=' || true)"; test ! -w /opt/math; test "$(wc -l < /proc/net/route)" -eq 1; test -w /tmp; test "$(cat /sys/fs/cgroup/memory.max)" = 4294967296; test "$(cat /sys/fs/cgroup/pids.max)" = 128; read quota period < /sys/fs/cgroup/cpu.max; test "$quota" -eq "$((period * 2))"`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = box.Run(ctx, nil); err != nil {
		t.Fatalf("Lean executor profile: %v", err)
	}
	for _, statement := range []string{
		"∀ n : ℕ, n + 0 = n",
		"∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H",
		"∀ (f : ℕ → ℕ), Function.Injective f → Function.Injective f",
		"∀ (F : Type) [Field F] [DecidableEq F] (W : WeierstrassCurve F) (P : WeierstrassCurve.Affine.Point (WeierstrassCurve.toAffine W)), P + 0 = P",
	} {
		t.Run(statement, func(t *testing.T) {
			r, err := n.Run(ctx, NativeInput{Statement: statement, Operation: "formalize"})
			if err != nil || r.ProofStatus != "unverified" {
				t.Fatalf("formalize: %+v %v", r, err)
			}
		})
	}
	for _, in := range []NativeInput{{Statement: "∀ n : ℕ, n + 0 = n", Operation: "prove", Recipe: "simp"}, {Statement: "∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H", Operation: "prove", Recipe: "simp"}, {Statement: "(1 : ℕ) = 0", Operation: "refute", Recipe: "decide"}} {
		t.Run(in.Statement, func(t *testing.T) {
			r, err := n.Run(ctx, in)
			if err != nil || r.ReplayStatus != "matched" || r.ProofStatus != "unverified" {
				t.Fatalf("replay: %+v %v", r, err)
			}
		})
	}
	rejected := func(in NativeInput, mode, data string) {
		t.Helper()
		src, err := nativeSource(in, mode, data)
		if err != nil {
			t.Fatal(err)
		}
		_, err = n.run(ctx, src)
		var exit *executor.DockerExitError
		if !errors.As(err, &exit) || exit.Code != 1 || strings.Contains(err.Error(), "cleanup unconfirmed") || !regexp.MustCompile(`Probe\.lean:\d+:\d+: error(?:\([^)]+\))?:`).MatchString(exit.Output) {
			t.Fatalf("expected actual Lean diagnostic, got %v", err)
		}
	}
	for _, bad := range []string{"Nat", "UnknownNativeConstant", "by sorry", "True\n#check Nat"} {
		rejected(NativeInput{Statement: bad, Operation: "formalize"}, "", "")
	}
	failed, err := n.Run(ctx, NativeInput{Statement: "False", Operation: "prove", Recipe: "simp"})
	if err != nil || failed.Status != "unknown" || failed.ReplayStatus != "" || failed.ProofStatus != "unverified" {
		t.Fatalf("actual inconclusive search: %+v %v", failed, err)
	}
	for _, tc := range []struct{ statement, mode, data string }{{"False", "replay", "True.intro"}, {"False", "replay", "by sorry"}, {"True", "replay", "by native_decide"}} {
		rejected(NativeInput{Statement: tc.statement, Operation: "prove", Recipe: "simp"}, tc.mode, tc.data)
	}
}
