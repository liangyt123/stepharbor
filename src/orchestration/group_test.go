package orchestration

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestChildIDPreservesPersistedFormat(t *testing.T) {
	for _, id := range []string{"", strings.Repeat("f", 64), "g:中\x00"} {
		group := Group{ID: id}
		for _, index := range []int{math.MinInt, -1, 0, 9, 10, 99, 100, MaxChildren - 1, math.MaxInt} {
			want := fmt.Sprintf("child:%s:%d", id, index)
			if got := group.ChildID(index); got != want {
				t.Errorf("ChildID(%d) = %q, want %q", index, got, want)
			}
		}
	}
}
