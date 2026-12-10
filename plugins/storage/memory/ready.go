package memory

import (
	"strings"
	"sync"
)

type readyRoute struct {
	kind, version string
}

type readyWaiter struct {
	signal chan struct{}
	refs   int
}

type readyRoutes struct {
	mu      sync.Mutex
	waiters map[readyRoute]*readyWaiter
}

// SubscribeReady follows the same kind and version matching as Claim.
func (s *Store) SubscribeReady(kind, version string) (func() <-chan struct{}, func()) {
	subscriptions := &s.ready
	route := readyRoute{kind, version}
	subscriptions.mu.Lock()
	if subscriptions.waiters == nil {
		subscriptions.waiters = make(map[readyRoute]*readyWaiter)
	}
	waiter := subscriptions.waiters[route]
	if waiter == nil {
		waiter = &readyWaiter{}
		subscriptions.waiters[route] = waiter
	}
	waiter.refs++
	subscriptions.mu.Unlock()

	return func() <-chan struct{} {
			subscriptions.mu.Lock()
			defer subscriptions.mu.Unlock()
			if waiter.signal == nil {
				waiter.signal = make(chan struct{})
			}
			return waiter.signal
		}, func() {
			subscriptions.mu.Lock()
			defer subscriptions.mu.Unlock()
			waiter.refs--
			if waiter.refs == 0 {
				delete(subscriptions.waiters, route)
			}
		}
}

func (s *readyRoutes) notify(first readyRoute, more map[readyRoute]struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifyRoute(first)
	for route := range more {
		s.notifyRoute(route)
	}
}

func (s *readyRoutes) notifyRoute(route readyRoute) {
	s.notifyWaiter(s.waiters[route])
	// Workers also claim namespace wildcards such as workflow.*.
	for offset := 0; offset < len(route.kind); {
		dot := strings.IndexByte(route.kind[offset:], '.')
		if dot < 0 {
			break
		}
		offset += dot + 1
		s.notifyWaiter(s.waiters[readyRoute{route.kind[:offset] + "*", route.version}])
	}
}

func (s *readyRoutes) notifyWaiter(waiter *readyWaiter) {
	if waiter != nil && waiter.signal != nil {
		close(waiter.signal)
		waiter.signal = nil
	}
}
