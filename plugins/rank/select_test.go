package rank

import "testing"

func TestSelectMapsFiltersAndOrders(t *testing.T) {
	got := Select(make([]candidate, 0, 4), []int{1, 2, 3, 4}, 2, func(id int) (candidate, bool) {
		return candidate{id: id, score: id}, id != 4
	}, better)
	if len(got) != 2 || got[0].id != 3 || got[1].id != 2 {
		t.Fatalf("selection: %v", got)
	}
}

func TestSelectInPlace(t *testing.T) {
	items := []candidate{{1, 4}, {2, 2}, {3, 8}, {4, 3}}
	got := Select(items[:0], items, 2, func(c candidate) (candidate, bool) {
		c.score++
		return c, c.id != 1
	}, better)
	if len(got) != 2 || got[0] != (candidate{3, 9}) || got[1] != (candidate{4, 4}) || &got[0] != &items[0] {
		t.Fatalf("in-place result: %v", got)
	}
}
