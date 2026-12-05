package batch

import "context"

// ExecuteOne adapts a single caller to a batch handler. A nil processor
// runs a batch of one immediately; wait is used only for queued execution.
// Both modes require exactly one result before running post-reply work.
func ExecuteOne[Q, R any](ctx context.Context, processor *Processor[Q, R], request Q, handle func(context.Context, []Q) Outcome[R], wait func(func() error) error) (R, error) {
	if processor != nil {
		return processor.SubmitWhile(ctx, request, wait)
	}
	var zero R
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	outcome := handle(ctx, []Q{request})
	if len(outcome.Results) != 1 {
		return zero, ErrResultCount
	}
	result := outcome.Results[0]
	if outcome.AfterReply != nil {
		outcome.AfterReply()
	}
	return result.Value, result.Err
}

// CloseAndWait stops a processor and joins its workers. A nil processor
// represents immediate execution and has no background lifecycle.
func CloseAndWait[Q, R any](processor *Processor[Q, R]) {
	if processor != nil {
		processor.Close()
		<-processor.Done()
	}
}
