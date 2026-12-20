package vmselect_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vminsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

// cluster is a one-level cluster built from the standalone packages.
type cluster struct {
	network *testcontainers.DockerNetwork
	storage *vmstorage.Container
	insert  *vminsert.Container
	sel     *vmselect.Container
}

// runCluster starts a vmstorage node ("vmstorage-0"), a vminsert node
// ("vminsert") and a vmselect node ("vmselect") on a new network. The options
// are passed to vmselect.
func runCluster(t *testing.T, opts ...testcontainers.ContainerCustomizer) cluster {
	t.Helper()

	nw := vmtest.NewNetwork(t)

	return cluster{
		network: nw,
		storage: vmtest.RunVMStorage(t, nw, "vmstorage-0"),
		insert:  vmtest.RunVMInsert(t, nw, "vminsert", vminsert.WithStorageNodes("vmstorage-0:8400")),
		sel: vmtest.RunVMSelect(t, nw, "vmselect", append([]testcontainers.ContainerCustomizer{
			vmselect.WithStorageNodes("vmstorage-0:8401"),
		}, opts...)...),
	}
}

func TestRun(t *testing.T) {
	c := runCluster(t)

	endpoint := vmtest.URL(t, c.sel.HTTPEndpoint)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)

	t.Run("flags", func(t *testing.T) {
		// Run sets no flag of its own.
		require.Equal(t, map[string]string{"-storageNode": "vmstorage-0:8401"}, vmtest.Flags(t, endpoint))
	})

	t.Run("urls", func(t *testing.T) {
		require.Equal(t, endpoint+"/select/1:2/prometheus", vmtest.TenantURL(t, c.sel.SelectURL, "1:2"))
		require.Equal(t, endpoint+"/select/multitenant/prometheus", vmtest.TenantURL(t, c.sel.SelectURL, "multitenant"))
		require.Equal(t, endpoint+"/select/prometheus", vmtest.TenantURL(t, c.sel.SelectURL, ""))
	})

	t.Run("query", func(t *testing.T) {
		vmtest.ImportPrometheus(t, vmtest.TenantURL(t, c.insert.InsertURL, "1:2"), "select_test 12\n")

		// The sample of tenant 1:2 is read through each form of the select
		// URL. Queries hide the samples of the last 30 seconds by default.
		fresh := vmtest.WithParam("latency_offset", "1ms")

		vmtest.FlushUntil(t, c.storage, func(collect *assert.CollectT) {
			samples := vmtest.Query(collect, vmtest.TenantURL(collect, c.sel.SelectURL, "1:2"), "select_test", fresh)
			require.Equal(collect, []vmtest.Sample{
				{Metric: map[string]string{"__name__": "select_test"}, Value: "12"},
			}, samples)
		})

		samples := vmtest.Query(t, vmtest.TenantURL(t, c.sel.SelectURL, ""), "select_test", fresh, vmtest.WithTenant(1, 2))
		require.Equal(t, []vmtest.Sample{
			{Metric: map[string]string{"__name__": "select_test"}, Value: "12"},
		}, samples)

		// The multitenant URL returns the tenant in two labels.
		samples = vmtest.Query(t, vmtest.TenantURL(t, c.sel.SelectURL, "multitenant"), "select_test", fresh)
		require.Equal(t, []vmtest.Sample{
			{Metric: map[string]string{"__name__": "select_test", "vm_account_id": "1", "vm_project_id": "2"}, Value: "12"},
		}, samples)
	})
}

func TestRun_options(t *testing.T) {
	c := runCluster(t,
		vmselect.WithReplicationFactor(1),
		vmselect.WithClusterNativeListenAddr(":8401"),
		vmselect.WithLatencyOffset(0),
	)

	require.Equal(t, map[string]string{
		"-storageNode":             "vmstorage-0:8401",
		"-replicationFactor":       "1",
		"-clusternativeListenAddr": ":8401",
		"-search.latencyOffset":    "0s",
	}, vmtest.Flags(t, vmtest.URL(t, c.sel.HTTPEndpoint)))

	// With a zero latency offset, a query without the "latency_offset"
	// argument returns the sample that was just ingested.
	vmtest.ImportPrometheus(t, vmtest.TenantURL(t, c.insert.InsertURL, "0"), "latency_test 7\n")

	selectURL := vmtest.TenantURL(t, c.sel.SelectURL, "0")
	vmtest.FlushUntil(t, c.storage, func(collect *assert.CollectT) {
		samples := vmtest.Query(collect, selectURL, "latency_test")
		require.Len(collect, samples, 1)
		require.Equal(collect, "7", samples[0].Value)
	})
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opt     testcontainers.CustomizeRequestOption
		wantErr string
	}{
		{name: "storage-node-with-scheme", opt: vmselect.WithStorageNodes("http://vmstorage-0:8401"), wantErr: `storage node address must be host:port without a URL scheme`},
		{name: "zero-replication-factor", opt: vmselect.WithReplicationFactor(0), wantErr: "replication factor must be at least 1, got 0"},
		{name: "empty-cluster-native-listen-addr", opt: vmselect.WithClusterNativeListenAddr(""), wantErr: "cluster native listen address must not be empty"},
		{name: "negative-latency-offset", opt: vmselect.WithLatencyOffset(-time.Second), wantErr: "latency offset must not be negative, got -1s"},
		{name: "negative-dedup-min-scrape-interval", opt: vmselect.WithDedupMinScrapeInterval(-time.Second), wantErr: "dedup min scrape interval must not be negative, got -1s"},
		{name: "vmalert-proxy-url-without-scheme", opt: vmselect.WithVMAlertProxyURL("vmalert:8880"), wantErr: `invalid vmalert proxy URL: must be an absolute http or https URL`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{}
			require.EqualError(t, tt.opt(req), tt.wantErr)
			require.Empty(t, req.Cmd)

			// Run returns the error before it creates the container.
			ctr, err := vmselect.Run(context.Background(), vmtest.VMSelectImage, vmselect.WithStorageNodes("vmstorage-0:8401"), tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmselect")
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
				vmselect.WithStorageNodes("vmstorage-0:8401"),
				testcontainers.WithCmd("-replicationFactor=1"),
			},
			wantErr: "storage node is required: use WithStorageNodes",
		},
		{
			name:    "trailing-comma",
			opts:    []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("-storageNode=vmstorage-0:8401,")},
			wantErr: `storage node address must not be empty`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmselect.Run(context.Background(), vmtest.VMSelectImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmselect")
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
			testcontainers.WithCmdArgs("-storageNode=vmstorage-0:8401,vmstorage-1:8401"),
		}},
		{name: "env", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": "vmstorage-0:8401,vmstorage-1:8401"}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run accepts the storage nodes and waits until vmselect can
			// query them.
			sel := vmtest.RunVMSelect(t, nw, "vmselect-"+tt.name, tt.opts...)

			require.Equal(t, "vmstorage-0:8401,vmstorage-1:8401", vmtest.Flags(t, vmtest.URL(t, sel.HTTPEndpoint))["-storageNode"])
		})
	}
}

func TestRun_unreachableStorageNode(t *testing.T) {
	nw := vmtest.NewNetwork(t)

	vmtest.RunVMStorage(t, nw, "vmstorage-0")

	// Run waits until vmselect can query every storage node, so it does not
	// return although one of the two is reachable. The context is canceled 5
	// seconds after the container is created: the time spent before that
	// (pulling the image, starting the reaper) does not count.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cancelAfterCreate := testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PostCreates: []testcontainers.ContainerHook{
			func(context.Context, testcontainers.Container) error {
				timer := time.AfterFunc(5*time.Second, cancel)
				t.Cleanup(func() { timer.Stop() })

				return nil
			},
		},
	})

	sel, err := vmselect.Run(ctx, vmtest.VMSelectImage,
		network.WithNetwork([]string{"vmselect"}, nw),
		vmselect.WithStorageNodes("vmstorage-0:8401", "missing:8401"),
		cancelAfterCreate,
	)
	testcontainers.CleanupContainer(t, sel)
	require.ErrorContains(t, err, "run vmselect")
	require.ErrorContains(t, err, "wait until ready")
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, sel)
}
