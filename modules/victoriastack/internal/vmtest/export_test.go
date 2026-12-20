package vmtest

import "time"

// The timeouts of the package, before SetTimeouts changes them.
const (
	DefaultRequestTimeout    = requestTimeout
	DefaultEventuallyTimeout = eventuallyTimeout
	DefaultEventuallyTick    = eventuallyTick
)

// SetTimeouts replaces the timeouts of the package. It must be called before
// the tests start: a retry loop that times out leaves a goroutine behind,
// which still reads them.
func SetTimeouts(request, eventually, tick time.Duration) {
	timeouts.request, timeouts.eventually, timeouts.tick = request, eventually, tick
}
