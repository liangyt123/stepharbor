package orchestration

import "context"

// TreeLifecycle is the root cancellation and recovery contract.
type TreeLifecycle interface {
	CancelTree(context.Context, string, string, string, string) error
	RunTreeRecovery(context.Context, func(error))
}
