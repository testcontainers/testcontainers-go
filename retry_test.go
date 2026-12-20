package testcontainers

import (
	"context"
	"errors"
	"testing"

	"github.com/cenkalti/backoff/v7"
	"github.com/stretchr/testify/require"
)

func TestRetry(t *testing.T) {
	errOp := errors.New("operation failed")

	t.Run("permanent", func(t *testing.T) {
		_, err := retry(context.Background(), func() (int, error) {
			return 0, backoff.Permanent(errOp)
		})
		require.Same(t, errOp, err, "a permanent error should be returned as is")
	})

	t.Run("exhausted", func(t *testing.T) {
		_, err := retry(context.Background(), func() (int, error) {
			return 0, errOp
		}, backoff.WithMaxTries(2), backoff.WithBackOff(&backoff.ZeroBackOff{}))
		require.ErrorIs(t, err, errOp)
		require.ErrorIs(t, err, backoff.ErrExhausted)
	})

	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		_, err := retry(ctx, func() (int, error) {
			cancel()
			return 0, errOp
		})
		require.ErrorIs(t, err, errOp)
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("success", func(t *testing.T) {
		var calls int
		res, err := retry(context.Background(), func() (int, error) {
			calls++
			if calls < 2 {
				return 0, errOp
			}
			return 42, nil
		}, backoff.WithBackOff(&backoff.ZeroBackOff{}))
		require.NoError(t, err)
		require.Equal(t, 42, res)
		require.Equal(t, 2, calls)
	})
}
