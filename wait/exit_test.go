package wait_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/wait"
)

func TestWaitForExit(t *testing.T) {
	target := newMockStrategyTarget(t)
	target.EXPECT().State(anyContext).
		Return(&container.State{Running: false}, nil)

	wg := wait.NewExitStrategy().WithExitTimeout(100 * time.Millisecond)
	err := wg.WaitUntilReady(context.Background(), target)
	require.NoError(t, err)
}

// TestWaitForExitStopsAtTimeout checks that a poll interval longer than the timeout does not
// delay the return.
func TestWaitForExitStopsAtTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		target := newMockStrategyTarget(t)
		target.EXPECT().State(anyContext).
			Return(&container.State{Running: true}, nil)

		start := time.Now()
		err := wait.NewExitStrategy().
			WithPollInterval(time.Hour).
			WithExitTimeout(time.Second).
			WaitUntilReady(context.Background(), target)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, time.Second, time.Since(start))
	})
}
