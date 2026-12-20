package vminsert_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vminsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
	"github.com/testcontainers/testcontainers-go/network"
)

func TestRun(t *testing.T) {
	nw := vmtest.NewNetwork(t)

	storages := vmtest.StorageNodes{
		vmtest.RunVMStorage(t, nw, "vmstorage-0"),
		vmtest.RunVMStorage(t, nw, "vmstorage-1"),
	}
	ctr := vmtest.RunVMInsert(t, nw, "vminsert", vminsert.WithStorageNodes("vmstorage-0:8400", "vmstorage-1:8400"))
	sel := vmtest.RunVMSelect(t, nw, "vmselect", vmselect.WithStorageNodes("vmstorage-0:8401", "vmstorage-1:8401"))

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)

	t.Run("flags", func(t *testing.T) {
		// Run sets no flag of its own.
		require.Equal(t, map[string]string{"-storageNode": "vmstorage-0:8400,vmstorage-1:8400"}, vmtest.Flags(t, endpoint))
	})

	t.Run("urls", func(t *testing.T) {
		require.Equal(t, endpoint+"/insert/1:2/prometheus", vmtest.TenantURL(t, ctr.InsertURL, "1:2"))
		require.Equal(t, endpoint+"/insert/multitenant/prometheus", vmtest.TenantURL(t, ctr.InsertURL, "multitenant"))
		require.Equal(t, endpoint+"/insert/prometheus", vmtest.TenantURL(t, ctr.InsertURL, ""))
		require.Equal(t, endpoint+"/insert/0/prometheus/api/v1/write", vmtest.TenantURL(t, ctr.RemoteWriteURL, "0"))
	})

	t.Run("ingest", func(t *testing.T) {
		// One sample for tenant 1:2 through each form of the insert URL.
		vmtest.ImportPrometheus(t, vmtest.TenantURL(t, ctr.InsertURL, "1:2"), `insert_test{tenant_from="url"} 1`+"\n")
		vmtest.ImportPrometheus(t, vmtest.TenantURL(t, ctr.InsertURL, ""), `insert_test{tenant_from="headers"} 1`+"\n",
			vmtest.WithTenant(1, 2))
		vmtest.ImportPrometheus(t, vmtest.TenantURL(t, ctr.InsertURL, "multitenant"),
			`insert_test{tenant_from="labels",vm_account_id="1",vm_project_id="2"} 1`+"\n")

		selectURL := vmtest.TenantURL(t, sel.SelectURL, "1:2")
		vmtest.FlushUntil(t, storages, func(collect *assert.CollectT) {
			series := vmtest.Export(collect, selectURL, "insert_test")
			metrics := make([]map[string]string, 0, len(series))
			for _, s := range series {
				metrics = append(metrics, s.Metric)
			}

			require.ElementsMatch(collect, []map[string]string{
				{"__name__": "insert_test", "tenant_from": "url"},
				{"__name__": "insert_test", "tenant_from": "headers"},
				{"__name__": "insert_test", "tenant_from": "labels"},
			}, metrics)
		})
	})
}

func TestRun_options(t *testing.T) {
	nw := vmtest.NewNetwork(t)

	storages := vmtest.StorageNodes{
		vmtest.RunVMStorage(t, nw, "vmstorage-0"),
		vmtest.RunVMStorage(t, nw, "vmstorage-1"),
	}
	ctr := vmtest.RunVMInsert(t, nw, "vminsert",
		vminsert.WithStorageNodes("vmstorage-0:8400", "vmstorage-1:8400"),
		vminsert.WithReplicationFactor(2),
		vminsert.WithClusterNativeListenAddr(":8400"),
		vminsert.WithDisableRerouting(),
		vminsert.WithDisableReroutingOnUnavailable(),
	)

	require.Equal(t, map[string]string{
		"-storageNode":                   "vmstorage-0:8400,vmstorage-1:8400",
		"-replicationFactor":             "2",
		"-clusternativeListenAddr":       ":8400",
		"-disableRerouting":              "true",
		"-disableReroutingOnUnavailable": "true",
	}, vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint)))

	// With a replication factor of 2, each of the two storage nodes gets a
	// copy of every sample.
	vmtest.ImportPrometheus(t, vmtest.TenantURL(t, ctr.InsertURL, "0"),
		"replication_test{series=\"a\"} 1\nreplication_test{series=\"b\"} 2\nreplication_test{series=\"c\"} 3\n")

	vmtest.Eventually(t, func(collect *assert.CollectT) {
		for _, storage := range storages {
			page := vmtest.Get(collect, vmtest.URL(collect, storage.HTTPEndpoint)+"/metrics")
			require.GreaterOrEqual(collect, vmtest.MetricSum(page, "vm_vminsert_metrics_read_total"), 3.0)
		}
	})
}

func TestRun_reuseByName(t *testing.T) {
	nw := vmtest.NewNetwork(t)
	vmtest.RunVMStorage(t, nw, "vmstorage-0")

	t.Run("ready-with-fewer-nodes-than-requested", func(t *testing.T) {
		reuse := testcontainers.WithReuseByName(fmt.Sprintf("vminsert-reuse-%d", time.Now().UnixNano()))
		first := vmtest.RunVMInsert(t, nw, "vminsert", reuse, vminsert.WithStorageNodes("vmstorage-0:8400"))

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		reused, err := vminsert.Run(ctx, vmtest.VMInsertImage, reuse, vminsert.WithStorageNodes("vmstorage-0:8400", "extra:8400"))
		require.NoError(t, err)
		require.Equal(t, first.GetContainerID(), reused.GetContainerID())
	})

	t.Run("wait-for-every-existing-node", func(t *testing.T) {
		reuse := testcontainers.WithReuseByName(fmt.Sprintf("vminsert-reuse-%d", time.Now().UnixNano()))
		// vmstorage's HTTP port accepts a connection but never completes the storage handshake.
		first, err := vminsert.Run(t.Context(), vmtest.VMInsertImage, reuse, network.WithNetwork(nil, nw),
			vminsert.WithStorageNodes("vmstorage-0:8400", "vmstorage-0:8482"),
			testcontainers.WithCmdArgs("-rpc.handshakeTimeout=1m"),
			testcontainers.WithWaitStrategy(vmnode.HealthWait("8480/tcp")),
		)
		testcontainers.CleanupContainer(t, first, testcontainers.StopTimeout(0))
		require.NoError(t, err)

		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		_, err = vminsert.Run(ctx, vmtest.VMInsertImage, reuse)
		require.ErrorContains(t, err, "wait until ready")
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opt     testcontainers.CustomizeRequestOption
		wantErr string
	}{
		{name: "storage-node-with-scheme", opt: vminsert.WithStorageNodes("http://vmstorage-0:8400"), wantErr: `storage node address must be host:port without a URL scheme`},
		{name: "zero-replication-factor", opt: vminsert.WithReplicationFactor(0), wantErr: "replication factor must be at least 1, got 0"},
		{name: "empty-cluster-native-listen-addr", opt: vminsert.WithClusterNativeListenAddr(""), wantErr: "cluster native listen address must not be empty"},
		{name: "nil-relabel-config", opt: vminsert.WithRelabelConfig(nil), wantErr: "relabel config reader must not be nil"},
		{name: "empty-relabel-config-file", opt: vminsert.WithRelabelConfigFile(""), wantErr: "relabel config file path must not be empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{}
			require.EqualError(t, tt.opt(req), tt.wantErr)
			require.Empty(t, req.Cmd)

			// Run returns the error before it creates the container.
			ctr, err := vminsert.Run(context.Background(), vmtest.VMInsertImage, vminsert.WithStorageNodes("vmstorage-0:8400"), tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vminsert")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_missingStorageNode(t *testing.T) {
	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "no-options", wantErr: "storage node is required: use WithStorageNodes"},
		// Run checks the final command: WithCmd drops the flag of the option
		// passed before it.
		{
			name: "replaced-by-cmd",
			opts: []testcontainers.ContainerCustomizer{
				vminsert.WithStorageNodes("vmstorage-0:8400"),
				testcontainers.WithCmd("-replicationFactor=1"),
			},
			wantErr: "storage node is required: use WithStorageNodes",
		},
		{
			name:    "trailing-comma",
			opts:    []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("-storageNode=vmstorage-0:8400,")},
			wantErr: `storage node address must not be empty`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vminsert.Run(context.Background(), vmtest.VMInsertImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vminsert")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_storageNodesWithoutOption(t *testing.T) {
	nw := vmtest.NewNetwork(t)

	vmtest.RunVMStorage(t, nw, "vmstorage-0")
	vmtest.RunVMStorage(t, nw, "vmstorage-1")

	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "cmd-args", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-storageNode=vmstorage-0:8400,vmstorage-1:8400"),
		}},
		{name: "env", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": "vmstorage-0:8400,vmstorage-1:8400"}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run accepts the storage nodes and waits until vminsert has
			// connected to both of them.
			ctr := vmtest.RunVMInsert(t, nw, "vminsert-"+tt.name, tt.opts...)

			require.Equal(t, "vmstorage-0:8400,vmstorage-1:8400", vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-storageNode"])
		})
	}
}

func TestRun_unreachableStorageNode(t *testing.T) {
	nw := vmtest.NewNetwork(t)

	vmtest.RunVMStorage(t, nw, "vmstorage-0")

	tests := []struct {
		name string
		addr string
	}{
		// The host name does not resolve, so vminsert reports the node as
		// unreachable.
		{name: "unknown-host", addr: "missing:8400"},
		// The HTTP port of vmstorage accepts the connection but does not
		// answer the RPC handshake, so vminsert gives up after 5 seconds
		// ("-rpc.handshakeTimeout"). Until then it reports the node as
		// reachable, as it does for every node before it connects to it.
		{name: "no-handshake", addr: "vmstorage-0:8482"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run waits until vminsert has connected to every storage node,
			// so it does not return although one of the two is connected.
			// The context is canceled 8 seconds after the container is
			// created: the time spent before that (pulling the image,
			// starting the reaper) does not count, and the wait covers the
			// handshake timeout.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			cancelAfterCreate := testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
				PostCreates: []testcontainers.ContainerHook{
					func(context.Context, testcontainers.Container) error {
						timer := time.AfterFunc(8*time.Second, cancel)
						t.Cleanup(func() { timer.Stop() })

						return nil
					},
				},
			})

			ctr, err := vminsert.Run(ctx, vmtest.VMInsertImage,
				network.WithNetwork([]string{"vminsert-" + tt.name}, nw),
				vminsert.WithStorageNodes("vmstorage-0:8400", tt.addr),
				cancelAfterCreate,
			)
			// In the "no-handshake" case, vminsert does not exit within the
			// 10 seconds that a container gets to stop, so the container is
			// killed at once.
			testcontainers.CleanupContainer(t, ctr, testcontainers.StopTimeout(0))
			require.ErrorContains(t, err, "run vminsert")
			require.ErrorContains(t, err, "wait until ready")
			require.ErrorIs(t, err, context.Canceled)
			require.NotNil(t, ctr)
		})
	}
}
