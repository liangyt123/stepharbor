package main

import (
	"context"
	"testing"
)

func TestCheckedProofRejectsWrongSource(t *testing.T) {
	ctx := context.Background()
	for _, proof := range []FormalProof{
		{Status: "proved", Source: "other", SourceSHA256: sourceDigest("other")},
		{Status: "proved", Source: "expected", SourceSHA256: sourceDigest("other")},
	} {
		if _, err := checkedProof(ctx, "expected", "simp", func(context.Context, string, string) FormalProof { return proof }); err == nil {
			t.Fatal("altered receipt accepted")
		}
	}
}
