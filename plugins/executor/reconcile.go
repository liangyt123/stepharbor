package executor

import "context"

// SubmitConfirmed performs one explicit idempotent submission and validates
// the response. The caller must persist the exact Spec before submission.
// It never retries an ambiguous result or changes the execution identity.
func SubmitConfirmed(ctx context.Context, remote Executor, spec Spec) (Status, error) {
	if remote == nil || ctx == nil {
		return Status{}, ErrInvalid
	}
	if err := spec.Validate(); err != nil {
		return Status{}, err
	}
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	status, err := remote.Submit(ctx, spec)
	return confirmed(spec.ID, status, err)
}

// InspectConfirmed reads the trusted remote status by durable identity.
// A missing execution remains missing; no automatic submission follows.
func InspectConfirmed(ctx context.Context, remote Executor, id string) (Status, error) {
	if remote == nil || ctx == nil || !ValidID(id) {
		return Status{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	status, err := remote.Inspect(ctx, id)
	return confirmed(id, status, err)
}

// CancelConfirmed requests cancellation once and validates the response.
// A nonterminal response is not proof that the execution has stopped.
func CancelConfirmed(ctx context.Context, remote Executor, id string) (Status, error) {
	if remote == nil || ctx == nil || !ValidID(id) {
		return Status{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	status, err := remote.Cancel(ctx, id)
	return confirmed(id, status, err)
}

func confirmed(id string, status Status, err error) (Status, error) {
	if err != nil {
		return Status{}, err
	}
	if err := status.Validate(id); err != nil {
		return Status{}, err
	}
	return status, nil
}
