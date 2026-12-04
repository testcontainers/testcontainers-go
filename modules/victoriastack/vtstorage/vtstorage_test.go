package vtstorage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtstorage"
)

const testImage = "victoriametrics/victoria-traces:v0.13.0"

// noLatencyOffset makes a LogsQL query return the spans that are newer than
// the latency offset too.
var noLatencyOffset = vmtest.WithParam("disable_latency_offset", "1")

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vtstorage.Run(ctx, testImage)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)

	// Run sets no flag by default.
	require.Empty(t, vmtest.Flags(t, endpoint))

	// The node serves the ingestion and querying APIs itself.
	traceID := vmtest.NewTraceID()
	vmtest.IngestSpans(t, endpoint+"/insert/opentelemetry/v1/traces", []vmtest.Span{
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-run", Name: "first"},
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-run", Name: "second"},
	})

	// One flush is enough for the spans sent to the node directly: the query
	// that follows it sees all of them.
	require.NoError(t, ctr.ForceFlush(ctx))
	require.Equal(t, 2, vmtest.LogsQLCount(t, endpoint, "trace_id:="+traceID, noLatencyOffset))
}

func TestWithRetentionPeriod(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vtstorage.WithRetentionPeriod("2d")(&req))
	require.Equal(t, []string{"-retentionPeriod=2d"}, req.Cmd)
}

func TestWithIndexFlushInterval(t *testing.T) {
	ctx := context.Background()

	ctr, err := vtstorage.Run(ctx, testImage, vtstorage.WithIndexFlushInterval(time.Second))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "1s", vmtest.Flags(t, endpoint)["-insert.indexFlushInterval"])

	span := vmtest.Span{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID(), Service: "tc-index", Name: "op"}
	vmtest.IngestSpans(t, endpoint+"/insert/opentelemetry/v1/traces", []vmtest.Span{span})

	// The lookup by ID returns 404 until the trace ID is in the index: about
	// two seconds with this interval, and at least 10 seconds with the default
	// one of 20s, so the trace must be found within 8 seconds.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		require.NoError(collect, ctr.ForceFlush(ctx))
		spans := vmtest.JaegerTrace(collect, endpoint, span.TraceID)
		require.Equal(collect, []vmtest.JaegerSpan{{SpanID: span.SpanID, Operation: "op", Service: "tc-index"}}, spans)
	}, 8*time.Second, 250*time.Millisecond)
}

func TestRun_storageNodeRejected(t *testing.T) {
	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "flag", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-storageNode=vtstorage-0:10428"),
		}},
		{name: "environment", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": "vtstorage-0:10428"}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run fails before it creates a container.
			ctr, err := vtstorage.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vtstorage: ")
			require.ErrorContains(t, err, "a storage node must not set -storageNode")
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	// VictoriaTraces exits at startup with a retention period below one day.
	// Run returns the container together with the error, so that the caller
	// can terminate it.
	ctr, err := vtstorage.Run(context.Background(), testImage, vtstorage.WithRetentionPeriod("1h"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vtstorage: ")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}
