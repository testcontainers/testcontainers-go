package vtsingle

import (
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithRetentionPeriod sets the "-retentionPeriod" flag, e.g. "1d", "2w" or
// "1y". The value is a number with an optional suffix (s, h, d, w, M, y); a
// number without a suffix is a number of months. The upstream default is "7d"
// and the minimum is one day: with a smaller value VictoriaTraces exits at
// startup. Spans with timestamps older than the retention period are dropped
// on ingestion, while the ingestion request still succeeds. The option
// returns an error if the period is empty.
func WithRetentionPeriod(period string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRetentionPeriod(period)
}

// WithLatencyOffset sets the "-search.latencyOffset" flag: the Jaeger and
// Tempo searches (e.g. "/select/jaeger/api/traces?service=<name>") and the
// LogsQL queries hide the spans whose timestamps are within the last d. The
// upstream default is 30s. With 0, a span is searchable as soon as it is
// flushed, see [Container.ForceFlush]. A LogsQL query can also skip the
// offset with the "disable_latency_offset=1" query argument. Looking up a
// trace by its ID does not depend on the offset. The option returns an error
// if d is negative.
func WithLatencyOffset(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithLatencyOffset(d)
}

// WithIndexFlushInterval sets the "-insert.indexFlushInterval" flag: how
// long, at most, a new trace ID waits before it is written to the trace ID
// index. Until then, looking up the trace by its ID returns 404 Not Found
// with the Jaeger API ("/select/jaeger/api/traces/<trace_id>") and 200 OK
// with empty "batches" with the Tempo API
// ("/select/tempo/api/traces/<trace_id>"). The upstream default is 20s. With
// one second, a trace is available by its ID within a few seconds. The
// option returns an error if d is not positive.
func WithIndexFlushInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithIndexFlushInterval(d)
}
