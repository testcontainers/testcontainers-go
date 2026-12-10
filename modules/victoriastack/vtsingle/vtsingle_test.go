package vtsingle_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtsingle"
)

const testImage = "victoriametrics/victoria-traces:v0.13.0"

// noLatencyOffset makes a LogsQL query return the spans that are newer than
// the latency offset too.
var noLatencyOffset = vmtest.WithParam("disable_latency_offset", "1")

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vtsingle.Run(ctx, testImage)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	tracesURL := vmtest.URL(t, ctr.OTLPTracesURL)
	require.Equal(t, endpoint+"/insert/opentelemetry/v1/traces", tracesURL)

	// Run sets no flag by default.
	require.Empty(t, vmtest.Flags(t, endpoint))

	traceID := vmtest.NewTraceID()
	vmtest.IngestSpans(t, tracesURL, []vmtest.Span{
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-run", Name: "first"},
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-run", Name: "second"},
	})

	// On a single node one flush is enough: the query that follows it sees
	// all the spans.
	require.NoError(t, ctr.ForceFlush(ctx))
	require.Equal(t, 2, vmtest.LogsQLCount(t, endpoint, "trace_id:="+traceID, noLatencyOffset))
}

func TestWithRetentionPeriod(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vtsingle.WithRetentionPeriod("2d")(&req))
	require.Equal(t, []string{"-retentionPeriod=2d"}, req.Cmd)
}

func TestWithLatencyOffset(t *testing.T) {
	ctx := context.Background()

	ctr, err := vtsingle.Run(ctx, testImage, vtsingle.WithLatencyOffset(0))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "0s", vmtest.Flags(t, endpoint)["-search.latencyOffset"])

	// The span ended five seconds ago, so that a difference between the clocks
	// of the test and of the container cannot put it in the future.
	traceID := vmtest.NewTraceID()
	vmtest.IngestSpans(t, vmtest.URL(t, ctr.OTLPTracesURL), []vmtest.Span{
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-latency", Name: "op", End: time.Now().Add(-5 * time.Second)},
	})
	require.NoError(t, ctr.ForceFlush(ctx))

	// With the default offset of 30 seconds, both searches would skip the span.
	t.Run("jaeger-search", func(t *testing.T) {
		var search struct {
			Data []struct {
				TraceID string `json:"traceID"`
			} `json:"data"`
		}
		vmtest.GetJSON(t, endpoint+"/select/jaeger/api/traces", &search, vmtest.WithParam("service", "tc-latency"))
		require.Len(t, search.Data, 1)
		require.Equal(t, traceID, search.Data[0].TraceID)
	})

	t.Run("tempo-search", func(t *testing.T) {
		var search struct {
			Traces []struct {
				TraceID string `json:"traceID"`
			} `json:"traces"`
		}
		vmtest.GetJSON(t, endpoint+"/select/tempo/api/search", &search, vmtest.WithParam("q", `{ resource.service.name="tc-latency" }`))
		require.Len(t, search.Traces, 1)
		require.Equal(t, traceID, search.Traces[0].TraceID)
	})

	t.Run("jaeger-services-and-operations", func(t *testing.T) {
		var services, operations struct {
			Data []string `json:"data"`
		}
		vmtest.GetJSON(t, endpoint+"/select/jaeger/api/services", &services)
		require.Contains(t, services.Data, "tc-latency")
		vmtest.GetJSON(t, endpoint+"/select/jaeger/api/services/tc-latency/operations", &operations)
		require.Equal(t, []string{"op"}, operations.Data)
	})
}

func TestWithIndexFlushInterval(t *testing.T) {
	ctx := context.Background()

	ctr, err := vtsingle.Run(ctx, testImage, vtsingle.WithIndexFlushInterval(time.Second))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "1s", vmtest.Flags(t, endpoint)["-insert.indexFlushInterval"])

	span := vmtest.Span{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID(), Service: "tc-index", Name: "op"}
	vmtest.IngestSpans(t, vmtest.URL(t, ctr.OTLPTracesURL), []vmtest.Span{span})

	// The lookup by ID returns 404 until the trace ID is in the index: about
	// two seconds with this interval, and at least 10 seconds with the default
	// one of 20s, so the trace must be found within 8 seconds.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		require.NoError(collect, ctr.ForceFlush(ctx))
		spans := vmtest.JaegerTrace(collect, endpoint, span.TraceID)
		require.Equal(collect, []vmtest.JaegerSpan{{SpanID: span.SpanID, Operation: "op", Service: "tc-index"}}, spans)
	}, 8*time.Second, 250*time.Millisecond)
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opt     testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "empty-retention-period", opt: vtsingle.WithRetentionPeriod(""), wantErr: "retention period must not be empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run fails before it creates a container.
			ctr, err := vtsingle.Run(context.Background(), testImage, tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vtsingle: ")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	// VictoriaTraces exits at startup with a retention period below one day.
	// Run returns the container together with the error, so that the caller
	// can terminate it.
	ctr, err := vtsingle.Run(context.Background(), testImage, vtsingle.WithRetentionPeriod("1h"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vtsingle: ")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}
