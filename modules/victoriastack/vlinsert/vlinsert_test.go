package vlinsert_test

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
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlinsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage = "victoriametrics/victoria-logs:v1.55.0"

	// unreachableStorageNode is a storage node address that cannot be
	// resolved: vlinsert starts anyway.
	unreachableStorageNode = "vlstorage-unreachable:9428"

	// flushLogLine is what a VictoriaLogs node logs for every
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
				vlinsert.WithStorageNodes(unreachableStorageNode),
				testcontainers.WithCmd("-select.disable"),
			},
			wantErr: required,
		},
		{
			// VictoriaLogs ignores the variable without "-envflag.enable".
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
			ctr, err := vlinsert.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vlinsert")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_invalidOptions(t *testing.T) {
	ctr, err := vlinsert.Run(context.Background(), testImage, vlinsert.WithStorageNodes("http://vlstorage-0:9428"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vlinsert")
	require.ErrorContains(t, err, `storage node address must be host:port without a URL scheme`)
	require.Nil(t, ctr)
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	storage, err := vlstorage.Run(ctx, testImage, network.WithNetwork([]string{"vlstorage-0"}, nw))
	testcontainers.CleanupContainer(t, storage)
	require.NoError(t, err)

	ctr, err := vlinsert.Run(ctx, testImage,
		network.WithNetwork([]string{"vlinsert"}, nw),
		vlinsert.WithStorageNodes("vlstorage-0:9428"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint, err := ctr.HTTPEndpoint(ctx)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)

	insertURL, err := ctr.JSONLineURL(ctx)
	require.NoError(t, err)
	require.Equal(t, endpoint+"/insert/jsonline", insertURL)

	require.Equal(t, map[string]string{
		"-storageNode":    "vlstorage-0:9428",
		"-select.disable": "true",
	}, vmtest.Flags(t, endpoint))

	// The node does not serve queries.
	status, body := vmtest.Do(t, http.MethodGet, endpoint+"/select/logsql/query?query=*")
	require.Equal(t, http.StatusBadRequest, status)
	require.Contains(t, body, "-select.disable")

	// The logs reach the storage node.
	vmtest.IngestLogs(t, insertURL, []vmtest.LogEntry{{Msg: "stored", App: "tc-vlinsert"}})

	storageEndpoint := vmtest.URL(t, storage.HTTPEndpoint)
	vmtest.FlushUntil(t, ctr, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, storageEndpoint, "app:=tc-vlinsert"))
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
		{name: "entrypoint", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEntrypoint("/victoria-logs-prod", "-storageNode="+unreachableStorageNode),
		}},
		{name: "env", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": unreachableStorageNode}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vlinsert.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, unreachableStorageNode, vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-storageNode"])
		})
	}
}

func TestRun_selectDisableOverridden(t *testing.T) {
	// Run adds "-select.disable" before the user flags, so the user value
	// wins.
	ctr, err := vlinsert.Run(context.Background(), testImage,
		vlinsert.WithStorageNodes(unreachableStorageNode),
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

	// vlinsert starts without its storage node, and buffers the logs it
	// accepts. The container is killed at the end: on a graceful stop,
	// vlinsert would spend 5s ("-insert.drainTimeout") on the buffered logs.
	ctr, err := vlinsert.Run(ctx, testImage, vlinsert.WithStorageNodes("127.0.0.1:1"))
	testcontainers.CleanupContainer(t, ctr, testcontainers.StopTimeout(0))
	require.NoError(t, err)

	metricsURL := vmtest.URL(t, ctr.HTTPEndpoint) + "/metrics"
	ingest := func() {
		vmtest.IngestLogs(t, vmtest.URL(t, ctr.JSONLineURL), []vmtest.LogEntry{{Msg: "buffered", App: "tc-vlinsert"}})
	}
	ingest()
	// A send error on this fresh node means the background sender has taken
	// the batch and is retrying it. The explicit flush now has an empty buffer.
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		page := vmtest.Get(collect, metricsURL)
		require.Positive(collect, vmtest.MetricSum(page, "vl_insert_remote_send_errors_total"))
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

	// The insert path of two lower-level clusters: a vlstorage node and the
	// vlinsert node that sends logs to it.
	zones := []string{"az1", "az2"}
	lower := make([]testcontainers.Container, 0, 2*len(zones))
	for _, zone := range zones {
		storage, err := vlstorage.Run(ctx, testImage, network.WithNetwork([]string{zone + "-vlstorage"}, nw))
		testcontainers.CleanupContainer(t, storage)
		require.NoError(t, err)

		insert, err := vlinsert.Run(ctx, testImage,
			network.WithNetwork([]string{zone + "-vlinsert"}, nw),
			vlinsert.WithStorageNodes(zone+"-vlstorage:9428"),
		)
		testcontainers.CleanupContainer(t, insert)
		require.NoError(t, err)

		lower = append(lower, insert, storage)
	}

	topInsert, err := vlinsert.Run(ctx, testImage,
		network.WithNetwork([]string{"vlinsert"}, nw),
		vlinsert.WithStorageNodes("az1-vlinsert:9428", "az2-vlinsert:9428"),
	)
	testcontainers.CleanupContainer(t, topInsert)
	require.NoError(t, err)

	// A flush of the top-level vlinsert node reaches every node below it.
	// Reading logs back cannot show this, because they become searchable
	// within a few seconds without any flush, but the log of the nodes can:
	// a node logs every force flush request it handles.
	require.NoError(t, topInsert.ForceFlush(ctx))

	for _, ctr := range lower {
		vmtest.Eventually(t, func(collect *assert.CollectT) {
			require.Equal(collect, 1, strings.Count(vmtest.Logs(collect, ctr), flushLogLine))
		})
	}
}
