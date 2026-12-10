package model

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestJobIDKeepsQuotedHashEncoding(t *testing.T) {
	for _, pair := range [][2]string{
		{"run", "node"},
		{"a:b", "c"},
		{"a", "b:c"},
		{"", ""},
		{"escaped\"\\", "unicode-图\n"},
		{"\x00", "\xff"},
		{strings.Repeat("a", 128), strings.Repeat("b", 128)},
	} {
		want := fmt.Sprintf("dag:%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q", pair[0], pair[1]))))
		if got := JobID(pair[0], pair[1]); got != want {
			t.Errorf("JobID(%q, %q) = %s, want %s", pair[0], pair[1], got, want)
		}
	}
}
