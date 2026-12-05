package batch

import "context"

// Sink transfers copied slices to a single consumer without waiting for
// collection. It is for replayable effects, not durable acknowledgments.
// Cancellation may abandon queued work; the application owns recovery.
type Sink[T any] struct {
	queue chan []T
	limit int
}

func NewSink[T any](capacity, limit int) *Sink[T] {
	if capacity < 1 || limit < 1 {
		panic("invalid batch sink configuration")
	}
	return &Sink[T]{queue: make(chan []T, capacity), limit: limit}
}

// TrySubmit copies the slice, not the objects referenced by its elements.
// False means the caller retains responsibility for executing the effect.
func (s *Sink[T]) TrySubmit(ctx context.Context, items []T) bool {
	if len(items) == 0 {
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	owned := append([]T(nil), items...)
	select {
	case <-ctx.Done():
		return false
	case s.queue <- owned:
		return true
	default:
		return false
	}
}

// Run must have one consumer. It drains only already available batches and
// never passes more than limit items to handle. The handler owns errors.
func (s *Sink[T]) Run(ctx context.Context, handle func(context.Context, []T)) {
	for ctx.Err() == nil {
		var items []T
		select {
		case <-ctx.Done():
			return
		case items = <-s.queue:
		}
	collect:
		for len(items) < s.limit {
			select {
			case <-ctx.Done():
				return
			case next := <-s.queue:
				items = append(items, next...)
			default:
				break collect
			}
		}
		for len(items) > 0 && ctx.Err() == nil {
			n := len(items)
			if n > s.limit {
				n = s.limit
			}
			handle(ctx, items[:n:n])
			items = items[n:]
		}
	}
}
