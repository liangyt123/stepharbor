package executor

import "testing"

func TestExecutionID(t *testing.T) {
	id := ExecutionID("abc")
	if id != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" || !ValidID(id) {
		t.Fatalf("unexpected execution ID %q", id)
	}
	if ExecutionID("abc") != id || ExecutionID("abc:2") == id {
		t.Fatal("execution identity is not stable or distinct")
	}
}
