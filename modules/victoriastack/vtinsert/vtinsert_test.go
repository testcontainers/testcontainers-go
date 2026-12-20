package vtinsert_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtinsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage = "victoriametrics/victoria-traces:v0.13.0"

	// unreachableStorageNode is a storage node address that cannot be
	// resolved: vtinsert starts anyway.
	unreachableStorageNode = "vtstorage-unreachable:10428"

	// flushLogLine is what a VictoriaTraces node logs for every
	// "/internal/force_flush" request it handles.
	flushLogLine = "flushing storage to make pending data available for reading"
)

func TestRun_missingStorageNode(t *testing.T) {
	const required = "storage node is required: use WithStorageNodes"

	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "no-options", wantErr: required},
		{
			name: "replaced-by-cmd",
			opts: []testcontainers.ContainerCustomizer{
				vtinsert.WithStorageNodes(unreachableStorageNode),
				testcontainers.WithCmd("-select.disable"),
			},
			wantErr: required,
		},
		{
			// VictoriaTraces ignores the variable without "-envflag.enable".
			name: "env-without-envflag",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithEnv(map[string]string{"storageNode": unreachableStorageNode}),
			},
			wantErr: required,
		},
		{
			name: "empty-item",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithCmdArgs("-storageNode=" + unreachableStorageNode + ","),
			},
			wantErr: "storage node address must not be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vtinsert.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vtinsert")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_invalidOptions(t *testing.T) {
	ctr, err := vtinsert.Run(context.Background(), testImage, vtinsert.WithStorageNodes("http://vtstorage-0:10428"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vtinsert")
	require.ErrorContains(t, err, `storage node address must be host:port without a URL scheme`)
	require.Nil(t, ctr)
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	storage, err := vtstorage.Run(ctx, testImage, network.WithNetwork([]string{"vtstorage-0"}, nw))
	testcontainers.CleanupContainer(t, storage)
	require.NoError(t, err)

	ctr, err := vtinsert.Run(ctx, testImage,
		network.WithNetwork([]string{"vtinsert"}, nw),
		vtinsert.WithStorageNodes("vtstorage-0:10428"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint, err := ctr.HTTPEndpoint(ctx)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)

	tracesURL, err := ctr.OTLPTracesURL(ctx)
	require.NoError(t, err)
	require.Equal(t, endpoint+"/insert/opentelemetry/v1/traces", tracesURL)

	require.Equal(t, map[string]string{
		"-storageNode":    "vtstorage-0:10428",
		"-select.disable": "true",
	}, vmtest.Flags(t, endpoint))

	// The node does not serve queries.
	status, body := vmtest.Do(t, http.MethodGet, endpoint+"/select/logsql/query?query=*")
	require.Equal(t, http.StatusBadRequest, status)
	require.Contains(t, body, "-select.disable")

	// The spans reach the storage node.
	traceID := vmtest.NewTraceID()
	vmtest.IngestSpans(t, tracesURL, []vmtest.Span{
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-vtinsert", Name: "stored"},
	})

	// The storage node hides the spans of the last 30 seconds from the
	// queries it receives directly, unless they disable the latency offset.
	storageEndpoint := vmtest.URL(t, storage.HTTPEndpoint)
	vmtest.FlushUntil(t, ctr, func(collect *assert.CollectT) {
		count := vmtest.LogsQLCount(collect, storageEndpoint, "trace_id:="+traceID, vmtest.WithParam("disable_latency_offset", "1"))
		require.Equal(collect, 1, count)
	})
}

func TestRun_storageNodeWithoutOption(t *testing.T) {
	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "cmd-args", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-storageNode=" + unreachableStorageNode),
		}},
		{name: "env", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": unreachableStorageNode}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vtinsert.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, unreachableStorageNode, vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-storageNode"])
		})
	}
}

func TestRun_selectDisableOverridden(t *testing.T) {
	// Run adds "-select.disable" before the user flags, so the user value
	// wins.
	ctr, err := vtinsert.Run(context.Background(), testImage,
		vtinsert.WithStorageNodes(unreachableStorageNode),
		testcontainers.WithCmdArgs("-select.disable=false"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	// The node serves queries: this one is not rejected because of
	// "-select.disable", it fails because the storage node is unreachable.
	status, body := vmtest.Do(t, http.MethodGet, vmtest.URL(t, ctr.HTTPEndpoint)+"/select/logsql/query?query=*")
	require.Equal(t, http.StatusBadGateway, status, body)
	require.NotContains(t, body, "-select.disable")
}

func TestForceFlush_unreachableStorageNode(t *testing.T) {
	ctx := context.Background()

	// vtinsert starts without its storage node, and buffers the spans it
	// accepts. The container is killed at the end: on a graceful stop,
	// vtinsert would spend 5s ("-insert.drainTimeout") on the buffered spans.
	ctr, err := vtinsert.Run(ctx, testImage, vtinsert.WithStorageNodes("127.0.0.1:1"))
	testcontainers.CleanupContainer(t, ctr, testcontainers.StopTimeout(0))
	require.NoError(t, err)

	metricsURL := vmtest.URL(t, ctr.HTTPEndpoint) + "/metrics"
	ingest := func() {
		vmtest.IngestSpans(t, vmtest.URL(t, ctr.OTLPTracesURL), []vmtest.Span{
			{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID(), Service: "tc-vtinsert", Name: "buffered"},
		})
	}
	ingest()
	// A send error on this fresh node means the background sender has taken
	// the batch and is retrying it. The explicit flush now has an empty buffer.
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		page := vmtest.Get(collect, metricsURL)
		require.Positive(collect, vmtest.MetricSum(page, "vt_insert_remote_send_errors_total"))
	})
	flushCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	require.NoError(t, ctr.ForceFlush(flushCtx))

	// The background sender is still busy. A new batch is left for the
	// explicit flush to pick up, which blocks until the caller times out.
	ingest()
	blockedCtx, cancelBlocked := context.WithTimeout(ctx, 2*time.Second)
	defer cancelBlocked()
	require.ErrorIs(t, ctr.ForceFlush(blockedCtx), context.DeadlineExceeded)
}

func TestForceFlush_multiLevel(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	// The insert path of two lower-level clusters: a vtstorage node and the
	// vtinsert node that sends spans to it.
	zones := []string{"az1", "az2"}
	lower := make([]testcontainers.Container, 0, 2*len(zones))
	for _, zone := range zones {
		storage, err := vtstorage.Run(ctx, testImage, network.WithNetwork([]string{zone + "-vtstorage"}, nw))
		testcontainers.CleanupContainer(t, storage)
		require.NoError(t, err)

		insert, err := vtinsert.Run(ctx, testImage,
			network.WithNetwork([]string{zone + "-vtinsert"}, nw),
			vtinsert.WithStorageNodes(zone+"-vtstorage:10428"),
		)
		testcontainers.CleanupContainer(t, insert)
		require.NoError(t, err)

		lower = append(lower, insert, storage)
	}

	topInsert, err := vtinsert.Run(ctx, testImage,
		network.WithNetwork([]string{"vtinsert"}, nw),
		vtinsert.WithStorageNodes("az1-vtinsert:10428", "az2-vtinsert:10428"),
	)
	testcontainers.CleanupContainer(t, topInsert)
	require.NoError(t, err)

	// A flush of the top-level vtinsert node reaches every node below it.
	// Reading spans back cannot show this, because they become searchable
	// within a few seconds without any flush, but the log of the nodes can:
	// a node logs every force flush request it handles.
	require.NoError(t, topInsert.ForceFlush(ctx))

	for _, ctr := range lower {
		vmtest.Eventually(t, func(collect *assert.CollectT) {
			require.Equal(collect, 1, strings.Count(vmtest.Logs(collect, ctr), flushLogLine))
		})
	}
}
