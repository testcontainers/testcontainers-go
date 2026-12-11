package testcontainers

import (
	"context"
	"errors"

	"github.com/cenkalti/backoff/v7"
)

// retry calls backoff.Retry. If the operation failed with an error passed to
// backoff.Permanent, it returns that error as is, so it reads the same as it
// would without retries. It returns other failures as a *backoff.RetryError,
// which reports both why retrying stopped and the last error.
func retry[T any](ctx context.Context, operation backoff.Operation[T], opts ...backoff.RetryOption) (T, error) {
	res, err := backoff.Retry(ctx, operation, opts...)
	if re := backoff.AsRetryError(err); re != nil && errors.Is(re.Cause, backoff.ErrPermanent) {
		return res, re.LastErr
	}

	return res, err
}
