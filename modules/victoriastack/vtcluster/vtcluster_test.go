package vtcluster_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtcluster"
)

const (
	testImage = "victoriametrics/victoria-traces:v0.13.0"

	httpPort = "10428/tcp"
)

// withoutLatencyOffset makes a LogsQL query return the spans that are newer
// than the latency offset of vtselect, which is 30s by default.
var withoutLatencyOffset = vmtest.WithParam("disable_latency_offset", "1")

// runCluster starts a cluster and terminates it when the test ends.
func runCluster(t *testing.T, opts ...vtcluster.Option) *vtcluster.Cluster {
	t.Helper()

	c, err := vtcluster.Run(context.Background(), testImage, opts...)
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.NoError(t, err)
	require.NotNil(t, c)

	return c
}

// flags returns the flags set explicitly on a node of the cluster.
func flags(t *testing.T, node testcontainers.Container) map[string]string {
	t.Helper()

	return vmtest.Flags(t, vmtest.PortEndpoint(t, node, httpPort))
}

// command returns the command of the container of a node.
func command(t *testing.T, node testcontainers.Container) []string {
	t.Helper()

	info, err := node.Inspect(context.Background())
	require.NoError(t, err)

	return info.Config.Cmd
}

func TestRun(t *testing.T) {
	c := runCluster(t)

	t.Run("containers", func(t *testing.T) {
		ctx := context.Background()

		require.Len(t, c.VTStorages(), 1)
		require.Len(t, c.VTInserts(), 1)
		require.Len(t, c.VTSelects(), 1)
		require.NotNil(t, c.Network())

		for _, node := range slices.Concat(c.VTStorages(), c.VTInserts(), c.VTSelects()) {
			state, err := node.State(ctx)
			require.NoError(t, err)
			require.True(t, state.Running)

			networks, err := node.Networks(ctx)
			require.NoError(t, err)
			require.Equal(t, []string{c.Network().Name}, networks)
		}
	})

	t.Run("endpoints", func(t *testing.T) {
		insertEndpoint := vmtest.PortEndpoint(t, c.VTInsert(), httpPort)
		selectEndpoint := vmtest.PortEndpoint(t, c.VTSelect(), httpPort)

		require.Equal(t, insertEndpoint, vmtest.URL(t, c.InsertEndpoint))
		require.Equal(t, insertEndpoint+"/insert/opentelemetry/v1/traces", vmtest.URL(t, c.OTLPTracesURL))
		require.Equal(t, selectEndpoint, vmtest.URL(t, c.SelectEndpoint))

		require.Equal(t, "http://vtinsert:10428", c.InternalInsertEndpoint())
		require.Equal(t, "http://vtselect:10428", c.InternalSelectEndpoint())
	})

	t.Run("default-flags", func(t *testing.T) {
		// The module sets no flags on vtstorage, and only the role flags on
		// vtinsert and vtselect.
		require.Empty(t, flags(t, c.VTStorages()[0]))

		require.Equal(t, map[string]string{
			"-storageNode":    "vtstorage-0:10428",
			"-select.disable": "true",
		}, flags(t, c.VTInsert()))

		require.Equal(t, map[string]string{
			"-storageNode":    "vtstorage-0:10428",
			"-insert.disable": "true",
		}, flags(t, c.VTSelect()))
	})

	t.Run("tenants", func(t *testing.T) {
		tenant := vmtest.WithTenant(7, 9)
		span := vmtest.Span{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID(), Service: "checkout", Name: "pay"}
		vmtest.IngestSpans(t, vmtest.URL(t, c.OTLPTracesURL), []vmtest.Span{span}, tenant)

		endpoint := vmtest.URL(t, c.SelectEndpoint)
		query := "trace_id:=" + span.TraceID
		vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
			require.Equal(collect, 1, vmtest.LogsQLCount(collect, endpoint, query, withoutLatencyOffset, tenant))
		})
		require.Zero(t, vmtest.LogsQLCount(t, endpoint, query, withoutLatencyOffset), "default tenant")
		require.Zero(t, vmtest.LogsQLCount(t, endpoint, query, withoutLatencyOffset, vmtest.WithTenant(7, 0)), "different project")
		require.Zero(t, vmtest.LogsQLCount(t, endpoint, query, withoutLatencyOffset, vmtest.WithTenant(0, 9)), "different account")
	})
}

func TestWithStorageNodes(t *testing.T) {
	c := runCluster(t, vtcluster.WithStorageNodes(3))

	require.Len(t, c.VTStorages(), 3)

	// Many traces, so that every vtstorage node receives some of them.
	const traces = 40
	spans := make([]vmtest.Span, traces)
	for i := range spans {
		spans[i] = vmtest.Span{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID(), Service: "tc-storage-nodes", Name: "op"}
	}
	vmtest.IngestSpans(t, vmtest.URL(t, c.OTLPTracesURL), spans)

	// vtselect returns the spans of all the nodes, and a vtstorage node
	// queried directly only its own.
	const query = `"resource_attr:service.name":=tc-storage-nodes`
	selectEndpoint := vmtest.URL(t, c.SelectEndpoint)
	vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
		require.Equal(collect, traces, vmtest.LogsQLCount(collect, selectEndpoint, query, withoutLatencyOffset))
	})

	total := 0
	for i, storage := range c.VTStorages() {
		count := vmtest.LogsQLCount(t, vmtest.PortEndpoint(t, storage, httpPort), query, withoutLatencyOffset)
		require.Positivef(t, count, "vtstorage-%d", i)
		total += count
	}
	require.Equal(t, traces, total)
}

func TestRun_options(t *testing.T) {
	c := runCluster(t,
		vtcluster.WithStorageNodes(2),
		vtcluster.WithInsertNodes(2),
		vtcluster.WithSelectNodes(2),
		vtcluster.WithIndexFlushInterval(500*time.Millisecond),
		vtcluster.WithRetentionPeriod("1d"),
		vtcluster.WithLatencyOffset(90*time.Second),
		vtcluster.WithRetentionPeriod("2d"),
		vtcluster.WithVTStorageCustomizers(testcontainers.WithCmdArgs("-loggerLevel=WARN")),
		vtcluster.WithVTInsertCustomizers(testcontainers.WithCmdArgs("-insert.maxQueueDuration=10s")),
		vtcluster.WithVTSelectCustomizers(testcontainers.WithCmdArgs("-search.maxQueryDuration=10s")),
	)

	// Every node of a role gets the flags of the role, and only them.
	const storageNodes = "vtstorage-0:10428,vtstorage-1:10428"
	for i, node := range c.VTStorages() {
		require.Equalf(t, map[string]string{
			"-retentionPeriod":           "2d",
			"-insert.indexFlushInterval": "500ms",
			"-loggerLevel":               "WARN",
		}, flags(t, node), "vtstorage-%d", i)
	}
	for i, node := range c.VTInserts() {
		require.Equalf(t, map[string]string{
			"-storageNode":             storageNodes,
			"-select.disable":          "true",
			"-insert.maxQueueDuration": "10s",
		}, flags(t, node), "vtinsert-%d", i)
	}
	for i, node := range c.VTSelects() {
		require.Equalf(t, map[string]string{
			"-storageNode":             storageNodes,
			"-insert.disable":          "true",
			"-search.latencyOffset":    "1m30s",
			"-search.maxQueryDuration": "10s",
		}, flags(t, node), "vtselect-%d", i)
	}

	// The role customizers are applied after the module, so their flags come
	// last.
	require.Equal(t,
		[]string{"-insert.indexFlushInterval=500ms", "-retentionPeriod=1d", "-retentionPeriod=2d", "-loggerLevel=WARN"},
		command(t, c.VTStorages()[0]))
}

func TestWithLatencyOffset(t *testing.T) {
	c := runCluster(t, vtcluster.WithLatencyOffset(0))

	// The span ended five seconds ago, so that a difference between the clocks
	// of the test and of the containers cannot put it in the future. The
	// default offset of 30s would hide it.
	traceID := vmtest.NewTraceID()
	vmtest.IngestSpans(t, vmtest.URL(t, c.OTLPTracesURL), []vmtest.Span{
		{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-latency-offset", Name: "op", End: time.Now().Add(-5 * time.Second)},
	})

	// Wait until the span is searchable, with a query that has no offset.
	selectEndpoint := vmtest.URL(t, c.SelectEndpoint)
	vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, selectEndpoint, "trace_id:="+traceID, withoutLatencyOffset))
	})

	// The queries that apply the offset return it too.
	require.Equal(t, 1, vmtest.LogsQLCount(t, selectEndpoint, "trace_id:="+traceID))

	var search struct {
		Data []struct {
			TraceID string `json:"traceID"`
		} `json:"data"`
	}
	vmtest.GetJSON(t, selectEndpoint+"/select/jaeger/api/traces", &search, vmtest.WithParam("service", "tc-latency-offset"))
	require.Len(t, search.Data, 1)
	require.Equal(t, traceID, search.Data[0].TraceID)
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opt     vtcluster.Option
		wantErr string
	}{
		{
			name:    "zero-storage-nodes",
			opt:     vtcluster.WithStorageNodes(0),
			wantErr: "run vtcluster: storage nodes must be at least 1, got 0",
		},
		{
			name:    "zero-insert-nodes",
			opt:     vtcluster.WithInsertNodes(0),
			wantErr: "run vtcluster: insert nodes must be at least 1, got 0",
		},
		{
			name:    "negative-select-nodes",
			opt:     vtcluster.WithSelectNodes(-1),
			wantErr: "run vtcluster: select nodes must be at least 1, got -1",
		},
		{
			name:    "empty-retention-period",
			opt:     vtcluster.WithRetentionPeriod(""),
			wantErr: "run vtcluster: retention period must not be empty",
		},
		{
			name:    "negative-latency-offset",
			opt:     vtcluster.WithLatencyOffset(-time.Second),
			wantErr: "run vtcluster: latency offset must not be negative, got -1s",
		},
		{
			name:    "zero-index-flush-interval",
			opt:     vtcluster.WithIndexFlushInterval(0),
			wantErr: "run vtcluster: index flush interval must be positive, got 0s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := vtcluster.Run(context.Background(), testImage, tt.opt)
			t.Cleanup(func() {
				require.NoError(t, c.Terminate(context.Background()))
			})
			require.EqualError(t, err, tt.wantErr)
			require.Nil(t, c)
		})
	}
}

func TestRun_storageStartupFailure(t *testing.T) {
	// VictoriaTraces refuses to start with a retention period below one day:
	// the vtstorage node exits, and Run returns its error.
	c, err := vtcluster.Run(context.Background(), testImage, vtcluster.WithRetentionPeriod("1h"))
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.ErrorContains(t, err, "run vtcluster: run vtstorage-0: ")
	require.ErrorContains(t, err, "container exited")
	require.Nil(t, c)
}

func TestRun_selectWaitsForAllStorageNodes(t *testing.T) {
	// "-storageNode" is an array flag, so the user flag adds a node that does
	// not exist. vtselect reports healthy anyway, but its queries fail, so Run
	// waits until the context is canceled. The context is canceled 10s after
	// vtselect is created, so that the time spent on the earlier startup steps
	// (pulling the image, starting the reaper and the other nodes) does not
	// count.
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

	c, err := vtcluster.Run(ctx, testImage,
		vtcluster.WithVTSelectCustomizers(
			cancelAfterCreate,
			testcontainers.WithCmdArgs("-storageNode=vtstorage-missing:10428"),
		),
	)
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.ErrorContains(t, err, "run vtcluster: run vtselect-0: ")
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, c)
}

func TestCluster_ForceFlush(t *testing.T) {
	c := runCluster(t, vtcluster.WithInsertNodes(2))

	require.NoError(t, c.ForceFlush(context.Background()))

	// Every vtinsert node got the request: VictoriaTraces logs each flush
	// that it is asked for.
	for i, node := range c.VTInserts() {
		vmtest.Eventually(t, func(collect *assert.CollectT) {
			require.Containsf(collect, vmtest.Logs(collect, node),
				"flushing storage to make pending data available for reading", "vtinsert-%d", i)
		})
	}
}

func TestCluster_Terminate(t *testing.T) {
	ctx := context.Background()
	c := runCluster(t)

	require.NoError(t, c.Terminate(ctx))

	// A terminated cluster has no containers and no network.
	require.Empty(t, c.VTStorages())
	require.Empty(t, c.VTInserts())
	require.Empty(t, c.VTSelects())
	require.Nil(t, c.VTInsert())
	require.Nil(t, c.VTSelect())
	require.Nil(t, c.Network())

	_, err := c.InsertEndpoint(ctx)
	require.EqualError(t, err, "insert endpoint: vtinsert is not running")
	_, err = c.OTLPTracesURL(ctx)
	require.EqualError(t, err, "otlp traces url: insert endpoint: vtinsert is not running")
	_, err = c.SelectEndpoint(ctx)
	require.EqualError(t, err, "select endpoint: vtselect is not running")
	require.EqualError(t, c.ForceFlush(ctx), "force flush: vtinsert is not running")

	// Terminating it again does nothing.
	require.NoError(t, c.Terminate(ctx))
}

func TestCluster_Terminate_nil(t *testing.T) {
	var c *vtcluster.Cluster
	require.NoError(t, c.Terminate(context.Background()))
}

func TestRun_storageFlagByRole(t *testing.T) {
	tests := []struct {
		name    string
		opt     vtcluster.Option
		wantErr string
	}{
		{
			name:    "insert",
			opt:     vtcluster.WithVTInsertCustomizers(testcontainers.WithCmd("-loggerLevel=INFO")),
			wantErr: "storage node is required",
		},
		{
			name:    "select",
			opt:     vtcluster.WithVTSelectCustomizers(testcontainers.WithCmd("-storageNode=")),
			wantErr: "storage node is required",
		},
		{
			name: "storage",
			opt: vtcluster.WithVTStorageCustomizers(
				testcontainers.WithCmdArgs("-envflag.enable"),
				testcontainers.WithEnv(map[string]string{"storageNode": "other"}),
			),
			wantErr: "storage node must not set -storageNode",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			c, err := vtcluster.Run(ctx, testImage, tt.opt)
			t.Cleanup(func() { require.NoError(t, c.Terminate(ctx)) })
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, c)
		})
	}
}
