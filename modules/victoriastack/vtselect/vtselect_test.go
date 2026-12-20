package vtselect_test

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
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage = "victoriametrics/victoria-traces:v0.13.0"

	// storageNode is the address of the vtstorage node that runStorage
	// starts.
	storageNode = "vtstorage-0:10428"

	// unreachableStorageNode is a storage node address that cannot be
	// resolved.
	unreachableStorageNode = "vtstorage-unreachable:10428"
)

// runStorage starts a vtstorage node on a new network, with the network alias
// "vtstorage-0", and returns both.
func runStorage(t *testing.T) (*testcontainers.DockerNetwork, *vtstorage.Container) {
	t.Helper()

	nw := vmtest.NewNetwork(t)

	storage, err := vtstorage.Run(context.Background(), testImage, network.WithNetwork([]string{"vtstorage-0"}, nw))
	testcontainers.CleanupContainer(t, storage)
	require.NoError(t, err)

	return nw, storage
}

// ingestSpan sends a span with a new trace ID to the storage node, which
// accepts spans like a single-node VictoriaTraces, and returns the trace ID.
func ingestSpan(t *testing.T, storage *vtstorage.Container) string {
	t.Helper()

	traceID := vmtest.NewTraceID()
	vmtest.IngestSpans(t, vmtest.URL(t, storage.HTTPEndpoint)+"/insert/opentelemetry/v1/traces", []vmtest.Span{
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-vtselect", Name: "stored"},
	})

	return traceID
}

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
				vtselect.WithStorageNodes(storageNode),
				testcontainers.WithCmd("-insert.disable"),
			},
			wantErr: required,
		},
		{
			// VictoriaTraces ignores the variable without "-envflag.enable".
			name: "env-without-envflag",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithEnv(map[string]string{"storageNode": storageNode}),
			},
			wantErr: required,
		},
		{
			name: "empty-item",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithCmdArgs("-storageNode=" + storageNode + ","),
			},
			wantErr: "storage node address must not be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vtselect.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vtselect")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		{
			name:    "storage-node-with-url-scheme",
			opts:    []testcontainers.ContainerCustomizer{vtselect.WithStorageNodes("http://vtstorage-0:10428")},
			wantErr: `storage node address must be host:port without a URL scheme`,
		},
		{
			name: "negative-latency-offset",
			opts: []testcontainers.ContainerCustomizer{
				vtselect.WithStorageNodes(storageNode),
				vtselect.WithLatencyOffset(-time.Second),
			},
			wantErr: "latency offset must not be negative, got -1s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vtselect.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vtselect")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	nw, storage := runStorage(t)

	ctr, err := vtselect.Run(ctx, testImage,
		network.WithNetwork([]string{"vtselect"}, nw),
		vtselect.WithStorageNodes(storageNode),
		vtselect.WithLatencyOffset(0),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint, err := ctr.HTTPEndpoint(ctx)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)

	require.Equal(t, map[string]string{
		"-storageNode":          storageNode,
		"-insert.disable":       "true",
		"-search.latencyOffset": "0s",
	}, vmtest.Flags(t, endpoint))

	// The node does not accept spans.
	status, body := vmtest.Do(t, http.MethodPost, endpoint+"/insert/opentelemetry/v1/traces",
		vmtest.WithBody("application/json", vmtest.OTLPTraces(t)))
	require.Equal(t, http.StatusBadRequest, status)
	require.Contains(t, body, "-insert.disable")

	// The node returns the spans of the storage node, also the fresh ones:
	// its latency offset is 0.
	traceID := ingestSpan(t, storage)

	vmtest.FlushUntil(t, storage, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, endpoint, "trace_id:="+traceID))
	})
}

func TestRun_unreachableStorageNode(t *testing.T) {
	// vtselect reports healthy, but its LogsQL probe fails with 502 while the
	// storage node is unreachable, so Run waits until the context is done.
	// The context is canceled 10s after the container is created, so that
	// the time spent before, e.g. on pulling the image, does not count.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cancelAfterCreate := testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PostCreates: []testcontainers.ContainerHook{
			func(context.Context, testcontainers.Container) error {
				timer := time.AfterFunc(10*time.Second, cancel)
				t.Cleanup(func() { timer.Stop() })

				return nil
			},
		},
	})

	ctr, err := vtselect.Run(ctx, testImage, vtselect.WithStorageNodes(unreachableStorageNode), cancelAfterCreate)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vtselect")
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, ctr)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))

	status, _ := vmtest.Do(t, http.MethodGet, endpoint+"/select/logsql/query?query=*&limit=1")
	require.Equal(t, http.StatusBadGateway, status)
}

func TestRun_storageNodeWithoutOption(t *testing.T) {
	nw, _ := runStorage(t)

	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "cmd-args", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-storageNode=" + storageNode),
		}},
		{name: "env", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": storageNode}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]testcontainers.ContainerCustomizer{network.WithNetwork([]string{"vtselect-" + tt.name}, nw)}, tt.opts...)
			ctr, err := vtselect.Run(context.Background(), testImage, opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, storageNode, vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-storageNode"])
		})
	}
}

func TestRun_insertDisableOverridden(t *testing.T) {
	nw, _ := runStorage(t)

	// Run adds "-insert.disable" before the user flags, so the user value
	// wins: the node accepts spans too, and forwards them to the storage
	// node.
	ctr, err := vtselect.Run(context.Background(), testImage,
		network.WithNetwork([]string{"vtselect"}, nw),
		vtselect.WithStorageNodes(storageNode),
		vtselect.WithLatencyOffset(0),
		testcontainers.WithCmdArgs("-insert.disable=false"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	traceID := vmtest.NewTraceID()
	vmtest.IngestSpans(t, endpoint+"/insert/opentelemetry/v1/traces", []vmtest.Span{
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-both-roles", Name: "both roles"},
	})

	// The spans become searchable within a few seconds without a flush.
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, endpoint, "trace_id:="+traceID))
	})
}

func TestWithLatencyOffset_multiLevel(t *testing.T) {
	ctx := context.Background()
	nw, storage := runStorage(t)

	// A lower-level vtselect node, and two top-level vtselect nodes that
	// query it. Only the first top-level node shows fresh spans.
	const hidden = time.Hour
	nodes := []struct {
		alias       string
		storageNode string
		offset      time.Duration
	}{
		{alias: "lower", storageNode: storageNode, offset: hidden},
		{alias: "top", storageNode: "lower:10428", offset: 0},
		{alias: "top-hidden", storageNode: "lower:10428", offset: hidden},
	}

	endpoints := map[string]string{}
	for _, node := range nodes {
		ctr, err := vtselect.Run(ctx, testImage,
			network.WithNetwork([]string{node.alias}, nw),
			vtselect.WithStorageNodes(node.storageNode),
			vtselect.WithLatencyOffset(node.offset),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)

		endpoints[node.alias] = vmtest.URL(t, ctr.HTTPEndpoint)
	}

	filter := "trace_id:=" + ingestSpan(t, storage)

	// The offset is applied by the node that receives the query from the
	// client: the top-level node without offset returns the fresh span,
	// although the lower-level node it queries hides it from its own clients.
	vmtest.FlushUntil(t, storage, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, endpoints["top"], filter))
	})
	require.Zero(t, vmtest.LogsQLCount(t, endpoints["lower"], filter))

	// The other top-level node hides the span, unless the query disables the
	// offset.
	require.Zero(t, vmtest.LogsQLCount(t, endpoints["top-hidden"], filter))
	require.Equal(t, 1, vmtest.LogsQLCount(t, endpoints["top-hidden"], filter, vmtest.WithParam("disable_latency_offset", "1")))
}
