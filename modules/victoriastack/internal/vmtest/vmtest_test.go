package vmtest_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

// What the helpers accept as a TestingT.
var (
	_ vmtest.TestingT = (*testing.T)(nil)
	_ vmtest.TestingT = testing.TB(nil)
	_ vmtest.TestingT = (*assert.CollectT)(nil)
)

// fakeT is a TestingT that records a failure instead of failing the test.
type fakeT struct {
	messages []string
	failed   bool
}

func (f *fakeT) Errorf(format string, args ...any) {
	f.messages = append(f.messages, fmt.Sprintf(format, args...))
}

// FailNow ends the goroutine, like the FailNow of a *testing.T.
func (f *fakeT) FailNow() {
	f.failed = true
	runtime.Goexit()
}

func (*fakeT) Helper() {}

// failure runs fn, which is expected to fail the TestingT it gets, and
// returns what fn reported.
func failure(t *testing.T, fn func(ft vmtest.TestingT)) string {
	t.Helper()

	ft := &fakeT{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(ft)
	}()
	<-done

	require.True(t, ft.failed, "the helper did not fail the test")

	return strings.Join(ft.messages, "\n")
}

// newServer starts an HTTP server that is closed when the test ends, and
// returns its URL.
func newServer(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return srv.URL
}

const (
	// The timeouts of the helpers during the tests of this package.
	testRequestTimeout    = 2 * time.Second
	testEventuallyTimeout = time.Second
	testEventuallyTick    = 10 * time.Millisecond
)

func TestMain(m *testing.M) {
	// The tests of the failures wait for a timeout, so shorten them all.
	vmtest.SetTimeouts(testRequestTimeout, testEventuallyTimeout, testEventuallyTick)

	os.Exit(m.Run())
}

// The godoc of the package states these values.
func TestDefaultTimeouts(t *testing.T) {
	require.Equal(t, 10*time.Second, vmtest.DefaultRequestTimeout)
	require.Equal(t, 30*time.Second, vmtest.DefaultEventuallyTimeout)
	require.Equal(t, 250*time.Millisecond, vmtest.DefaultEventuallyTick)
}

func TestEventually(t *testing.T) {
	attempts := 0
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		attempts++
		require.GreaterOrEqual(collect, attempts, 3)
	})
	require.Equal(t, 3, attempts)
}

func TestEventually_timeout(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.Eventually(ft, func(collect *assert.CollectT) {
			assert.Fail(collect, "not yet", "attempt %d", attempts.Add(1))
		})
	})
	require.Greater(t, attempts.Load(), int32(1))

	// The failures of the last attempt are reported.
	require.Contains(t, msg, "not yet")
	require.Contains(t, msg, "Condition never satisfied")
}

// flusher is a Flusher whose first calls fail.
type flusher struct {
	failures  int
	calls     int
	deadlines []time.Duration
}

func (f *flusher) ForceFlush(ctx context.Context) error {
	f.calls++

	if deadline, ok := ctx.Deadline(); ok {
		f.deadlines = append(f.deadlines, time.Until(deadline))
	}

	if f.calls <= f.failures {
		return errors.New("flush failed")
	}

	return nil
}

func TestFlushUntil(t *testing.T) {
	f := &flusher{failures: 2}

	var flushesSeen []int
	vmtest.FlushUntil(t, f, func(collect *assert.CollectT) {
		flushesSeen = append(flushesSeen, f.calls)
		require.Len(collect, flushesSeen, 2)
	})

	// The check does not run after a failed flush, and every attempt of the
	// check follows a new flush.
	require.Equal(t, []int{3, 4}, flushesSeen)

	// Every flush is limited by the request timeout.
	require.Len(t, f.deadlines, 4)
	for _, left := range f.deadlines {
		require.Greater(t, left, testRequestTimeout/2)
		require.LessOrEqual(t, left, testRequestTimeout)
	}
}

func TestFlushUntil_flushError(t *testing.T) {
	t.Parallel()

	var checked atomic.Bool
	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.FlushUntil(ft, &flusher{failures: math.MaxInt}, func(*assert.CollectT) {
			checked.Store(true)
		})
	})
	require.False(t, checked.Load())
	require.Contains(t, msg, "force flush")
	require.Contains(t, msg, "flush failed")
}

// The helpers work with the collector of an attempt.
func TestFlushUntil_helpers(t *testing.T) {
	var requests atomic.Int32
	url := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) < 3 {
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "OK")
	})

	var body string
	vmtest.FlushUntil(t, &flusher{}, func(collect *assert.CollectT) {
		body = vmtest.Get(collect, url)
	})
	require.Equal(t, "OK", body)
	require.Equal(t, int32(3), requests.Load())
}
