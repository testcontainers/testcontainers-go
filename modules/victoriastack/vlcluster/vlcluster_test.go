package vlcluster_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlcluster"
)

const (
	testImage = "victoriametrics/victoria-logs:v1.55.0"

	httpPort = "9428/tcp"
)

// runCluster starts a cluster and terminates it when the test ends.
func runCluster(t *testing.T, opts ...vlcluster.Option) *vlcluster.Cluster {
	t.Helper()

	c, err := vlcluster.Run(context.Background(), testImage, opts...)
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

		require.Len(t, c.VLStorages(), 1)
		require.Len(t, c.VLInserts(), 1)
		require.Len(t, c.VLSelects(), 1)
		require.NotNil(t, c.Network())

		for _, node := range slices.Concat(c.VLStorages(), c.VLInserts(), c.VLSelects()) {
			state, err := node.State(ctx)
			require.NoError(t, err)
			require.True(t, state.Running)

			networks, err := node.Networks(ctx)
			require.NoError(t, err)
			require.Equal(t, []string{c.Network().Name}, networks)
		}
	})

	t.Run("endpoints", func(t *testing.T) {
		insertEndpoint := vmtest.PortEndpoint(t, c.VLInsert(), httpPort)
		selectEndpoint := vmtest.PortEndpoint(t, c.VLSelect(), httpPort)

		require.Equal(t, insertEndpoint, vmtest.URL(t, c.InsertEndpoint))
		require.Equal(t, insertEndpoint+"/insert/jsonline", vmtest.URL(t, c.JSONLineURL))
		require.Equal(t, selectEndpoint, vmtest.URL(t, c.SelectEndpoint))

		require.Equal(t, "http://vlinsert:9428", c.InternalInsertEndpoint())
		require.Equal(t, "http://vlselect:9428", c.InternalSelectEndpoint())
	})

	t.Run("default-flags", func(t *testing.T) {
		// The module sets no flags on vlstorage, and only the role flags on
		// vlinsert and vlselect.
		require.Empty(t, flags(t, c.VLStorages()[0]))

		require.Equal(t, map[string]string{
			"-storageNode":    "vlstorage-0:9428",
			"-select.disable": "true",
		}, flags(t, c.VLInsert()))

		require.Equal(t, map[string]string{
			"-storageNode":    "vlstorage-0:9428",
			"-insert.disable": "true",
		}, flags(t, c.VLSelect()))
	})
}

func TestWithStorageNodes(t *testing.T) {
	c := runCluster(t, vlcluster.WithStorageNodes(3))

	require.Len(t, c.VLStorages(), 3)

	// Many small log streams, so that every vlstorage node receives some of
	// them.
	const streams = 30
	entries := make([]vmtest.LogEntry, streams)
	for i := range entries {
		entries[i] = vmtest.LogEntry{Msg: "storage-nodes", App: fmt.Sprintf("tc-shard-%d", i)}
	}
	vmtest.IngestLogs(t, vmtest.URL(t, c.JSONLineURL), entries)

	// vlselect returns the logs of all the nodes, and a vlstorage node queried
	// directly only its own.
	selectEndpoint := vmtest.URL(t, c.SelectEndpoint)
	vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
		require.Equal(collect, streams, vmtest.LogsQLCount(collect, selectEndpoint, "_msg:=storage-nodes"))
	})

	total := 0
	for i, storage := range c.VLStorages() {
		count := vmtest.LogsQLCount(t, vmtest.PortEndpoint(t, storage, httpPort), "_msg:=storage-nodes")
		require.Positivef(t, count, "vlstorage-%d", i)
		total += count
	}
	require.Equal(t, streams, total)
}

func TestRun_options(t *testing.T) {
	c := runCluster(t,
		vlcluster.WithStorageNodes(2),
		vlcluster.WithInsertNodes(2),
		vlcluster.WithSelectNodes(2),
		vlcluster.WithRetentionPeriod("2d"),
		vlcluster.WithVLStorageCustomizers(testcontainers.WithCmdArgs("-loggerLevel=WARN")),
		vlcluster.WithVLInsertCustomizers(testcontainers.WithCmdArgs("-insert.concurrency=4")),
		vlcluster.WithVLSelectCustomizers(testcontainers.WithCmdArgs("-search.maxQueryDuration=10s")),
	)

	// Every node of a role gets the flags of the role, and only them.
	const storageNodes = "vlstorage-0:9428,vlstorage-1:9428"
	for i, node := range c.VLStorages() {
		require.Equalf(t, map[string]string{
			"-retentionPeriod": "2d",
			"-loggerLevel":     "WARN",
		}, flags(t, node), "vlstorage-%d", i)
	}
	for i, node := range c.VLInserts() {
		require.Equalf(t, map[string]string{
			"-storageNode":        storageNodes,
			"-select.disable":     "true",
			"-insert.concurrency": "4",
		}, flags(t, node), "vlinsert-%d", i)
	}
	for i, node := range c.VLSelects() {
		require.Equalf(t, map[string]string{
			"-storageNode":             storageNodes,
			"-insert.disable":          "true",
			"-search.maxQueryDuration": "10s",
		}, flags(t, node), "vlselect-%d", i)
	}

	// The role customizers are applied after the module, so their flags come
	// last.
	require.Equal(t, []string{"-retentionPeriod=2d", "-loggerLevel=WARN"}, command(t, c.VLStorages()[0]))
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opt     vlcluster.Option
		wantErr string
	}{
		{
			name:    "zero-storage-nodes",
			opt:     vlcluster.WithStorageNodes(0),
			wantErr: "run vlcluster: storage nodes must be at least 1, got 0",
		},
		{
			name:    "zero-insert-nodes",
			opt:     vlcluster.WithInsertNodes(0),
			wantErr: "run vlcluster: insert nodes must be at least 1, got 0",
		},
		{
			name:    "negative-select-nodes",
			opt:     vlcluster.WithSelectNodes(-1),
			wantErr: "run vlcluster: select nodes must be at least 1, got -1",
		},
		{
			name:    "empty-retention-period",
			opt:     vlcluster.WithRetentionPeriod(""),
			wantErr: "run vlcluster: retention period must not be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := vlcluster.Run(context.Background(), testImage, tt.opt)
			t.Cleanup(func() {
				require.NoError(t, c.Terminate(context.Background()))
			})
			require.EqualError(t, err, tt.wantErr)
			require.Nil(t, c)
		})
	}
}

func TestRun_storageStartupFailure(t *testing.T) {
	// VictoriaLogs refuses to start with a retention period below one day:
	// the vlstorage node exits, and Run returns its error.
	c, err := vlcluster.Run(context.Background(), testImage, vlcluster.WithRetentionPeriod("1h"))
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.ErrorContains(t, err, "run vlcluster: run vlstorage-0: ")
	require.ErrorContains(t, err, "container exited")
	require.ErrorContains(t, err, "-retentionPeriod cannot be smaller than a day")
	require.Nil(t, c)
}

func TestRun_selectWaitsForAllStorageNodes(t *testing.T) {
	// "-storageNode" is an array flag, so the user flag adds a node that does
	// not exist. vlselect reports healthy anyway, but its queries fail, so Run
	// waits until the context is canceled. The context is canceled 10s after
	// vlselect is created, so that the time spent on the earlier startup steps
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

	c, err := vlcluster.Run(ctx, testImage,
		vlcluster.WithVLSelectCustomizers(
			cancelAfterCreate,
			testcontainers.WithCmdArgs("-storageNode=vlstorage-missing:9428"),
		),
	)
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.ErrorContains(t, err, "run vlcluster: run vlselect-0: ")
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, c)
}

func TestCluster_ForceFlush(t *testing.T) {
	c := runCluster(t, vlcluster.WithInsertNodes(2))

	require.NoError(t, c.ForceFlush(context.Background()))

	// Every vlinsert node got the request: VictoriaLogs logs each flush that
	// it is asked for.
	for i, node := range c.VLInserts() {
		vmtest.Eventually(t, func(collect *assert.CollectT) {
			require.Containsf(collect, vmtest.Logs(collect, node),
				"flushing storage to make pending data available for reading", "vlinsert-%d", i)
		})
	}
}

func TestCluster_Terminate(t *testing.T) {
	ctx := context.Background()
	c := runCluster(t)

	require.NoError(t, c.Terminate(ctx))

	// A terminated cluster has no containers and no network.
	require.Empty(t, c.VLStorages())
	require.Empty(t, c.VLInserts())
	require.Empty(t, c.VLSelects())
	require.Nil(t, c.VLInsert())
	require.Nil(t, c.VLSelect())
	require.Nil(t, c.Network())

	_, err := c.InsertEndpoint(ctx)
	require.EqualError(t, err, "insert endpoint: vlinsert is not running")
	_, err = c.JSONLineURL(ctx)
	require.EqualError(t, err, "json line url: insert endpoint: vlinsert is not running")
	_, err = c.SelectEndpoint(ctx)
	require.EqualError(t, err, "select endpoint: vlselect is not running")
	require.EqualError(t, c.ForceFlush(ctx), "force flush: vlinsert is not running")

	// Terminating it again does nothing.
	require.NoError(t, c.Terminate(ctx))
}

func TestCluster_Terminate_nil(t *testing.T) {
	var c *vlcluster.Cluster
	require.NoError(t, c.Terminate(context.Background()))
}

func TestRun_storageFlagByRole(t *testing.T) {
	tests := []struct {
		name    string
		opt     vlcluster.Option
		wantErr string
	}{
		{
			name:    "insert",
			opt:     vlcluster.WithVLInsertCustomizers(testcontainers.WithCmd("-loggerLevel=INFO")),
			wantErr: "storage node is required",
		},
		{
			name:    "select",
			opt:     vlcluster.WithVLSelectCustomizers(testcontainers.WithCmd("-storageNode=")),
			wantErr: "storage node is required",
		},
		{
			name: "storage",
			opt: vlcluster.WithVLStorageCustomizers(
				testcontainers.WithCmdArgs("-envflag.enable"),
				testcontainers.WithEnv(map[string]string{"storageNode": "other"}),
			),
			wantErr: "storage node must not set -storageNode",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			c, err := vlcluster.Run(ctx, testImage, tt.opt)
			t.Cleanup(func() { require.NoError(t, c.Terminate(ctx)) })
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, c)
		})
	}
}
