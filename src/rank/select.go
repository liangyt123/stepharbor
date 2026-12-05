package rank

// Select maps and filters input into dst, then returns its best k results.
// Passing dst[:0] reuses its storage. When I and O are the same type, dst
// may be input[:0] for in-place filtering. The selector runs once per input.
func Select[I, O any](dst []O, input []I, k int, selectOne func(I) (O, bool), better func(O, O) bool) []O {
	if k <= 0 {
		return dst[:0]
	}
	for _, item := range input {
		if value, ok := selectOne(item); ok {
			dst = append(dst, value)
		}
	}
	return TopK(dst, k, better)
}
