package lean

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/liangyt123/stepharbor/plugins/executor"
)

// NativeInput contains a Lean proposition, never a shell command. The
// experimental runner uses only an operator-configured isolated backend.
type NativeInput struct {
	Statement string
	Operation string
	Recipe    string
}

func (in NativeInput) Validate() error {
	if err := validateNativeTerm(in.Statement, 8192); err != nil {
		return err
	}
	switch in.Operation {
	case "formalize":
		if in.Recipe == "" {
			return nil
		}
	case "prove", "refute":
		switch in.Recipe {
		case "simp", "omega", "aesop", "decide", "exact":
			return nil
		}
	}
	return fmt.Errorf("invalid native operation or recipe")
}

// NativeResult is advisory only and cannot be used as a certified proof.
type NativeResult struct {
	Status               string
	ProofStatus          string
	InputSHA256          string
	Statement            string
	ReplayStatus         string   `json:",omitempty"`
	Polarity             string   `json:",omitempty"`
	Recipe               string   `json:",omitempty"`
	Image                string   `json:",omitempty"`
	Axioms               []string `json:",omitempty"`
	CandidateProofSHA256 string   `json:",omitempty"`
}

//go:embed native_probe.lean
var nativeProbe string

const nativeCommand = `export HOME=/tmp; export LEAN_PATH="$(cat /opt/math/lean-path)"; prefix="$(cat /opt/math/lean-prefix)"; cat > /tmp/Probe.lean; exec "$prefix/bin/lean" -DwarningAsError=true /tmp/Probe.lean`

type Native struct {
	run      func(context.Context, []byte) ([]byte, error)
	image    string
	Identity string
}

// OpenNative uses only the shared isolated Executor, with a fixed Lean profile.
func OpenNative(image string) (*Native, error) {
	binary, err := exec.LookPath("docker")
	if err != nil {
		return nil, err
	}
	box, err := executor.NewDockerWithLimits(binary, "/var/run/docker.sock", image, executor.DockerLimits{MemoryMiB: 4096, CPUs: 2, PIDs: 128, TmpMiB: 64, Timeout: 90 * time.Second}, "/bin/sh", "-ec", nativeCommand)
	if err != nil {
		return nil, err
	}
	return &Native{run: box.Run, image: image, Identity: fmt.Sprintf("executor-v1/%s/%x/%x", image, sha256.Sum256([]byte(nativeProbe)), sha256.Sum256([]byte(nativeCommand)))}, nil
}

func validateNativeTerm(s string, limit int) error {
	if !utf8.ValidString(s) || len(s) > limit || strings.TrimSpace(s) == "" {
		return fmt.Errorf("native term must contain 1..%d UTF-8 bytes", limit)
	}
	for _, r := range s {
		if r < 32 && r != '\t' && r != '\r' && r != '\n' || r == 127 {
			return fmt.Errorf("unsupported native term control character")
		}
	}
	return nil
}

// Only call after validateNativeTerm (or NativeInput.Validate).
func quoteNativeTerm(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s) + `"`
}

func nativeSource(in NativeInput, mode, data string) ([]byte, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	target := quoteNativeTerm(in.Statement)
	if in.Operation == "formalize" {
		return []byte(nativeProbe + "\nstepharbor_native_probe " + target + "\n"), nil
	}
	if mode != "search" && mode != "replay" {
		return nil, fmt.Errorf("invalid native mode")
	}
	if err := validateNativeTerm(data, 48*1024); err != nil {
		return nil, err
	}
	return []byte(nativeProbe + "\nstepharbor_native_check " + target + ` "` + in.Operation + `" "` + mode + `" ` + quoteNativeTerm(data) + "\n"), nil
}

type nativeMessage struct {
	Status    string
	Statement string
	Proof     string
	Axioms    []string
}

func decodeNativeMessage(raw []byte, proof bool) (nativeMessage, error) {
	marker := "STEPHARBOR_NATIVE "
	if proof {
		marker = "STEPHARBOR_NATIVE_CHECK "
	}
	var messages []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, marker) {
			messages = append(messages, strings.TrimPrefix(line, marker))
		}
	}
	if !utf8.Valid(raw) || len(messages) != 1 {
		return nativeMessage{}, fmt.Errorf("missing or ambiguous native Lean output")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(messages[0]), &fields); err != nil {
		return nativeMessage{}, err
	}
	if !proof && len(fields) != 1 || proof && len(fields) != 3 && len(fields) != 2 {
		return nativeMessage{}, fmt.Errorf("invalid native message fields")
	}
	var m nativeMessage
	if err := json.Unmarshal(fields["Statement"], &m.Statement); err != nil {
		return m, err
	}
	if err := validateNativeTerm(m.Statement, 48*1024); err != nil {
		return m, err
	}
	if !proof {
		return m, nil
	}
	if len(fields) == 2 {
		if err := json.Unmarshal(fields["Status"], &m.Status); err != nil || m.Status != "unknown" {
			return m, fmt.Errorf("invalid native search outcome")
		}
		return m, nil
	}
	if err := json.Unmarshal(fields["Proof"], &m.Proof); err != nil {
		return m, err
	}
	if err := validateNativeTerm(m.Proof, 48*1024); err != nil {
		return m, err
	}
	if err := json.Unmarshal(fields["Axioms"], &m.Axioms); err != nil || m.Axioms == nil {
		return m, fmt.Errorf("invalid native axioms")
	}
	for _, a := range m.Axioms {
		switch a {
		case "propext", "Classical.choice", "Quot.sound":
		default:
			return m, fmt.Errorf("unapproved native axiom")
		}
	}
	return m, nil
}

func (n *Native) Run(ctx context.Context, in NativeInput) (NativeResult, error) {
	if n == nil || n.run == nil {
		return NativeResult{}, fmt.Errorf("isolated native Lean not configured")
	}
	source, err := nativeSource(in, "search", in.Recipe)
	if err != nil {
		return NativeResult{}, err
	}
	raw, err := n.run(ctx, source)
	if err != nil {
		return NativeResult{}, err
	}
	candidate, err := decodeNativeMessage(raw, in.Operation != "formalize")
	if err != nil {
		return NativeResult{}, err
	}
	result := NativeResult{Status: "advisory", ProofStatus: "unverified", Statement: candidate.Statement, InputSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(in.Statement)))}
	if in.Operation == "formalize" {
		return result, nil
	}
	result.Polarity = in.Operation
	result.Recipe = in.Recipe
	result.Image = n.image
	if candidate.Status == "unknown" {
		result.Status = "unknown"
		return result, nil
	}
	source, err = nativeSource(in, "replay", candidate.Proof)
	if err != nil {
		return NativeResult{}, err
	}
	raw, err = n.run(ctx, source)
	if err != nil {
		return NativeResult{}, err
	}
	replay, err := decodeNativeMessage(raw, true)
	if err != nil {
		return NativeResult{}, err
	}
	sort.Strings(candidate.Axioms)
	sort.Strings(replay.Axioms)
	if replay.Status != "" || candidate.Statement != replay.Statement || !slices.Equal(candidate.Axioms, replay.Axioms) {
		return NativeResult{}, fmt.Errorf("native replay target or axioms mismatch")
	}
	result.Status = "experimental"
	result.ReplayStatus = "matched"
	result.Axioms = replay.Axioms
	result.CandidateProofSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(candidate.Proof)))
	return result, nil
}
