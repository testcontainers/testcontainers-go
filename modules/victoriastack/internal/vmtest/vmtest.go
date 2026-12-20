// Package vmtest holds the helpers shared by the tests of the victoriastack
// module: HTTP requests, the "/flags" page, retry loops, containers and
// networks, and the ingestion and querying APIs of VictoriaMetrics,
// VictoriaLogs and VictoriaTraces.
//
// The helpers fail the test themselves. Most of them take a [TestingT], so
// they work with a *testing.T and, inside the function passed to
// [Eventually] or [FlushUntil], with the *assert.CollectT of the attempt:
//
//	vmtest.FlushUntil(t, cluster, func(collect *assert.CollectT) {
//		count := vmtest.LogsQLCount(collect, endpoint, "app:=nginx")
//		require.Equal(collect, 3, count)
//	})
//
// Every HTTP request of the helpers is limited to 10 seconds, so a component
// that does not answer fails the test, or one attempt of a retry loop,
// instead of blocking it.
package vmtest

import (
	"context"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// requestTimeout limits an HTTP request, and a flush of FlushUntil.
	requestTimeout = 10 * time.Second

	// eventuallyTimeout and eventuallyTick are the timeout and the polling
	// interval of Eventually and FlushUntil.
	eventuallyTimeout = 30 * time.Second
	eventuallyTick    = 250 * time.Millisecond
)

// timeouts holds the timeouts in use. They are variables so that the tests
// of this package can shorten them.
var timeouts = struct {
	request, eventually, tick time.Duration
}{requestTimeout, eventuallyTimeout, eventuallyTick}

// TestingT is the part of *testing.T that the helpers use. A *testing.T, a
// testing.TB and an *assert.CollectT can be passed as a TestingT.
type TestingT interface {
	Errorf(format string, args ...any)
	FailNow()
	Helper()
}

// Eventually calls check until it passes: right away, and then every 250ms.
// It fails the test with the failures of the last finished attempt if check
// has not passed after 30 seconds.
//
// check passes if it reports no failure to collect. The helpers called by
// check must get collect, not the *testing.T of the test.
func Eventually(t TestingT, check func(collect *assert.CollectT)) {
	t.Helper()

	require.EventuallyWithT(t, check, timeouts.eventually, timeouts.tick)
}

// Flusher is a container or a cluster of this module that has a ForceFlush
// method.
type Flusher interface {
	ForceFlush(ctx context.Context) error
}

// FlushUntil is [Eventually] with a flush before every attempt: it calls
// flusher.ForceFlush and then check, until both succeed. Each flush is
// limited to 10 seconds.
//
// Data sent through an insert node can reach the storage nodes after a
// flush, so one flush followed by one query is not enough on a cluster or on
// an insert node: the flush has to be retried together with the query.
func FlushUntil(t TestingT, flusher Flusher, check func(collect *assert.CollectT)) {
	t.Helper()

	Eventually(t, func(collect *assert.CollectT) {
		ctx, cancel := context.WithTimeout(context.Background(), timeouts.request)
		defer cancel()

		require.NoError(collect, flusher.ForceFlush(ctx), "force flush")

		check(collect)
	})
}
