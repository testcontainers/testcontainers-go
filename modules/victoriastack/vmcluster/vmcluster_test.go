package vmcluster_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmcluster"
)

const (
	vmstorageImage = "victoriametrics/vmstorage:v1.158.0-cluster"
	vminsertImage  = "victoriametrics/vminsert:v1.158.0-cluster"
	vmselectImage  = "victoriametrics/vmselect:v1.158.0-cluster"

	vmstorageHTTPPort = "8482/tcp"
	vminsertHTTPPort  = "8480/tcp"
	vmselectHTTPPort  = "8481/tcp"
)

// fresh makes a query return the samples of the last 30 seconds, which the
// default "-search.latencyOffset" hides.
var fresh = vmtest.WithParam("latency_offset", "1ms")

// runCluster starts a cluster and terminates it when the test ends.
func runCluster(t *testing.T, opts ...vmcluster.Option) *vmcluster.Cluster {
	t.Helper()

	c, err := vmcluster.Run(context.Background(), vmstorageImage, vminsertImage, vmselectImage, opts...)
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.NoError(t, err)
	require.NotNil(t, c)

	return c
}

// flags returns the flags set explicitly on a node of the cluster.
func flags(t *testing.T, node testcontainers.Container, port string) map[string]string {
	t.Helper()

	return vmtest.Flags(t, vmtest.PortEndpoint(t, node, port))
}

// importPrometheus writes data, in the Prometheus text exposition format, to
// a tenant of the cluster.
func importPrometheus(t *testing.T, c *vmcluster.Cluster, tenant, data string, opts ...vmtest.RequestOption) {
	t.Helper()

	vmtest.ImportPrometheus(t, vmtest.TenantURL(t, c.InsertURL, tenant), data, opts...)
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	c := runCluster(t)

	t.Run("containers", func(t *testing.T) {
		require.Len(t, c.VMStorages(), 1)
		require.Len(t, c.VMInserts(), 1)
		require.Len(t, c.VMSelects(), 1)
		require.NotNil(t, c.Network())

		for _, ctr := range slices.Concat(c.VMStorages(), c.VMInserts(), c.VMSelects()) {
			state, err := ctr.State(ctx)
			require.NoError(t, err)
			require.True(t, state.Running)

			networks, err := ctr.Networks(ctx)
			require.NoError(t, err)
			require.Equal(t, []string{c.Network().Name}, networks)
		}
	})

	t.Run("urls", func(t *testing.T) {
		insertEndpoint := vmtest.PortEndpoint(t, c.VMInsert(), vminsertHTTPPort)
		selectEndpoint := vmtest.PortEndpoint(t, c.VMSelect(), vmselectHTTPPort)

		require.Equal(t, insertEndpoint+"/insert/1:2/prometheus", vmtest.TenantURL(t, c.InsertURL, "1:2"))
		require.Equal(t, insertEndpoint+"/insert/prometheus", vmtest.TenantURL(t, c.InsertURL, ""))
		require.Equal(t, insertEndpoint+"/insert/0/prometheus/api/v1/write", vmtest.TenantURL(t, c.RemoteWriteURL, "0"))
		require.Equal(t, selectEndpoint+"/select/multitenant/prometheus", vmtest.TenantURL(t, c.SelectURL, "multitenant"))
		require.Equal(t, selectEndpoint+"/select/prometheus", vmtest.TenantURL(t, c.SelectURL, ""))

		require.Equal(t, "http://vminsert:8480/insert/0/prometheus", c.InternalInsertURL("0"))
		require.Equal(t, "http://vmselect:8481/select/1:2/prometheus", c.InternalSelectURL("1:2"))
		require.Equal(t, "http://vmselect:8481/select/prometheus", c.InternalSelectURL(""))
	})

	t.Run("default-flags", func(t *testing.T) {
		// The module only tells vminsert and vmselect where vmstorage is:
		// every other flag keeps its upstream default.
		require.Empty(t, flags(t, c.VMStorages()[0], vmstorageHTTPPort))
		require.Equal(t, map[string]string{"-storageNode": "vmstorage-0:8400"}, flags(t, c.VMInsert(), vminsertHTTPPort))
		require.Equal(t, map[string]string{"-storageNode": "vmstorage-0:8401"}, flags(t, c.VMSelect(), vmselectHTTPPort))
	})

	t.Run("tenants", func(t *testing.T) {
		// One sample for each way to name the tenant of an insert request. The
		// "via" label tells the samples apart.
		importPrometheus(t, c, "0", `tenants_test{via="0"} 1`)
		importPrometheus(t, c, "1:2", `tenants_test{via="1:2"} 1`)
		importPrometheus(t, c, "", `tenants_test{via="no-tenant"} 1`)
		importPrometheus(t, c, "", `tenants_test{via="headers"} 1`, vmtest.WithTenant(1, 2))
		importPrometheus(t, c, "multitenant", `tenants_test{via="labels",vm_account_id="1",vm_project_id="2"} 1`)

		// via returns the "via" labels of the samples that a tenant holds.
		via := func(t vmtest.TestingT, tenant string, opts ...vmtest.RequestOption) []string {
			samples := vmtest.Query(t, vmtest.TenantURL(t, c.SelectURL, tenant), "tenants_test", append(opts, fresh)...)
			labels := make([]string, len(samples))
			for i, s := range samples {
				labels[i] = s.Metric["via"]
			}
			slices.Sort(labels)

			return labels
		}

		tenant0 := []string{"0", "no-tenant"}
		tenant12 := []string{"1:2", "headers", "labels"}

		vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
			require.Equal(collect, tenant0, via(collect, "0"))
			require.Equal(collect, tenant12, via(collect, "1:2"))
		})

		// "1" is the tenant 1:0, which holds nothing.
		require.Empty(t, via(t, "1"))

		// Without a tenant in the URL, the request headers name it, and it is
		// 0:0 without them.
		require.Equal(t, tenant0, via(t, ""))
		require.Equal(t, tenant12, via(t, "", vmtest.WithTenant(1, 2)))

		// "multitenant" reads all the tenants and labels the series with
		// theirs. vmselect caches the list of the tenants for minutes, so this
		// query must not run before every tenant is searchable.
		tenants := map[string]string{}
		for _, s := range vmtest.Query(t, vmtest.TenantURL(t, c.SelectURL, "multitenant"), "tenants_test", fresh) {
			tenants[s.Metric["via"]] = s.Metric["vm_account_id"] + ":" + s.Metric["vm_project_id"]
		}
		require.Equal(t, map[string]string{
			"0":         "0:0",
			"no-tenant": "0:0",
			"1:2":       "1:2",
			"headers":   "1:2",
			"labels":    "1:2",
		}, tenants)
	})
}

func TestRun_options(t *testing.T) {
	c := runCluster(t,
		vmcluster.WithRetentionPeriod("2d"),
		vmcluster.WithLatencyOffset(0),
		vmcluster.WithDedupMinScrapeInterval(time.Minute),
		vmcluster.WithDisableCache(),
		vmcluster.WithDisableRerouting(),
		vmcluster.WithDisableReroutingOnUnavailable(),
		vmcluster.WithVMStorageCustomizers(testcontainers.WithCmdArgs("-loggerLevel=WARN")),
		vmcluster.WithVMInsertCustomizers(testcontainers.WithCmdArgs("-maxLabelsPerTimeseries=10")),
		vmcluster.WithVMSelectCustomizers(testcontainers.WithCmdArgs("-search.maxSeries=1234")),
	)
	selectURL := vmtest.TenantURL(t, c.SelectURL, "0")

	t.Run("flags", func(t *testing.T) {
		// Every node runs with the flags of its role, and with no other flag.
		require.Equal(t, map[string]string{
			"-retentionPeriod":         "2d",
			"-dedup.minScrapeInterval": "1m0s",
			"-loggerLevel":             "WARN",
		}, flags(t, c.VMStorages()[0], vmstorageHTTPPort))

		require.Equal(t, map[string]string{
			"-storageNode":                   "vmstorage-0:8400",
			"-disableRerouting":              "true",
			"-disableReroutingOnUnavailable": "true",
			"-maxLabelsPerTimeseries":        "10",
		}, flags(t, c.VMInsert(), vminsertHTTPPort))

		require.Equal(t, map[string]string{
			"-storageNode":             "vmstorage-0:8401",
			"-dedup.minScrapeInterval": "1m0s",
			"-search.latencyOffset":    "0s",
			"-search.disableCache":     "true",
			"-search.maxSeries":        "1234",
		}, flags(t, c.VMSelect(), vmselectHTTPPort))
	})

	t.Run("latency-offset", func(t *testing.T) {
		// With a zero latency offset, a query without the latency_offset
		// argument returns a sample that has just been written.
		importPrometheus(t, c, "0", "latency_test 7")

		vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
			samples := vmtest.Query(collect, selectURL, "latency_test")
			require.Len(collect, samples, 1)
			require.Equal(collect, "7", samples[0].Value)
		})
	})

	t.Run("deduplication", func(t *testing.T) {
		// Two samples of a series in the same minute, the interval of the
		// deduplication: the cluster only returns the last one.
		first := time.Now().Truncate(time.Minute).Add(-2*time.Minute + 20*time.Second)
		importPrometheus(t, c, "0", fmt.Sprintf("dedup_test 1 %d\ndedup_test 2 %d\n",
			first.UnixMilli(), first.Add(10*time.Second).UnixMilli()))

		vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
			series := vmtest.Export(collect, selectURL, "dedup_test")
			require.Len(collect, series, 1)
			require.Equal(collect, []float64{2}, series[0].Values)
		})
	})
}

func TestWithReplicationFactor(t *testing.T) {
	c := runCluster(t,
		vmcluster.WithStorageNodes(2),
		vmcluster.WithReplicationFactor(2),
		vmcluster.WithDedupMinScrapeInterval(time.Millisecond),
	)

	const series = 3
	var data strings.Builder
	for i := range series {
		fmt.Fprintf(&data, "replication_test{series=\"%d\"} %d\n", i, i)
	}
	importPrometheus(t, c, "0", data.String())

	// Every vmstorage node gets a copy of every sample.
	for i, node := range c.VMStorages() {
		metricsURL := vmtest.PortEndpoint(t, node, vmstorageHTTPPort) + "/metrics"

		vmtest.Eventually(t, func(collect *assert.CollectT) {
			rows := vmtest.MetricSum(vmtest.Get(collect, metricsURL), "vm_vminsert_metrics_read_total")
			require.GreaterOrEqualf(collect, rows, float64(series), "rows received by vmstorage-%d", i)
		})
	}

	// vmselect reads the two copies of a sample and returns one of them.
	selectURL := vmtest.TenantURL(t, c.SelectURL, "0")

	vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
		exported := vmtest.Export(collect, selectURL, "replication_test")
		require.Len(collect, exported, series)
		for _, s := range exported {
			require.Len(collect, s.Values, 1, s.Metric)
		}
	})
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opts    []vmcluster.Option
		wantErr string
	}{
		{
			name:    "zero-storage-nodes",
			opts:    []vmcluster.Option{vmcluster.WithStorageNodes(0)},
			wantErr: "storage nodes must be at least 1, got 0",
		},
		{
			name:    "zero-insert-nodes",
			opts:    []vmcluster.Option{vmcluster.WithInsertNodes(0)},
			wantErr: "insert nodes must be at least 1, got 0",
		},
		{
			name:    "negative-select-nodes",
			opts:    []vmcluster.Option{vmcluster.WithSelectNodes(-1)},
			wantErr: "select nodes must be at least 1, got -1",
		},
		{
			name:    "zero-replication-factor",
			opts:    []vmcluster.Option{vmcluster.WithReplicationFactor(0)},
			wantErr: "replication factor must be at least 1, got 0",
		},
		{
			name:    "replication-factor-greater-than-nodes",
			opts:    []vmcluster.Option{vmcluster.WithReplicationFactor(3), vmcluster.WithStorageNodes(2)},
			wantErr: "replication factor 3 must not exceed the number of storage nodes 2",
		},
		{
			name:    "replication-factor-greater-than-default-nodes",
			opts:    []vmcluster.Option{vmcluster.WithReplicationFactor(2)},
			wantErr: "replication factor 2 must not exceed the number of storage nodes 1",
		},
		{
			name:    "empty-retention-period",
			opts:    []vmcluster.Option{vmcluster.WithRetentionPeriod("")},
			wantErr: "retention period must not be empty",
		},
		{
			name:    "negative-latency-offset",
			opts:    []vmcluster.Option{vmcluster.WithLatencyOffset(-time.Second)},
			wantErr: "latency offset must not be negative, got -1s",
		},
		{
			name:    "negative-dedup-min-scrape-interval",
			opts:    []vmcluster.Option{vmcluster.WithDedupMinScrapeInterval(-time.Second)},
			wantErr: "dedup min scrape interval must not be negative, got -1s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := vmcluster.Run(context.Background(), vmstorageImage, vminsertImage, vmselectImage, tt.opts...)
			t.Cleanup(func() {
				require.NoError(t, c.Terminate(context.Background()))
			})
			require.EqualError(t, err, "run vmcluster: "+tt.wantErr)
			require.Nil(t, c)
		})
	}
}

func TestRun_emptyImage(t *testing.T) {
	tests := []struct {
		name    string
		images  [3]string
		wantErr string
	}{
		{
			name:    "vmstorage",
			images:  [3]string{"", vminsertImage, vmselectImage},
			wantErr: "run vmcluster: image of vmstorage-0 must not be empty",
		},
		{
			name:    "vminsert",
			images:  [3]string{vmstorageImage, "", vmselectImage},
			wantErr: "run vmcluster: image of vminsert-0 must not be empty",
		},
		{
			name:    "vmselect",
			images:  [3]string{vmstorageImage, vminsertImage, ""},
			wantErr: "run vmcluster: image of vmselect-0 must not be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := vmcluster.Run(context.Background(), tt.images[0], tt.images[1], tt.images[2])
			t.Cleanup(func() {
				require.NoError(t, c.Terminate(context.Background()))
			})
			require.EqualError(t, err, tt.wantErr)
			require.Nil(t, c)
		})
	}
}

func TestRun_returnsPartialClusterAfterFailedRollback(t *testing.T) {
	ctx := context.Background()
	startErr := errors.New("insert setup failed")
	stopErr := errors.New("storage stop failed")
	c, err := vmcluster.Run(ctx, vmstorageImage, vminsertImage, vmselectImage,
		vmcluster.WithVMInsertCustomizers(testcontainers.CustomizeRequestOption(
			func(*testcontainers.GenericContainerRequest) error { return startErr },
		)),
		vmcluster.WithVMStorageCustomizers(testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PreStops: []testcontainers.ContainerHook{
				func(context.Context, testcontainers.Container) error { return stopErr },
			},
		})),
	)
	t.Cleanup(func() {
		stopErr = nil
		require.NoError(t, c.Terminate(ctx))
	})
	require.ErrorIs(t, err, startErr)
	require.ErrorIs(t, err, stopErr)
	require.NotNil(t, c)
	require.Len(t, c.VMStorages(), 1)
	require.NotNil(t, c.Network())

	stopErr = nil
	require.NoError(t, c.Terminate(ctx))
	require.Empty(t, c.VMStorages())
	require.Nil(t, c.Network())
}

func TestCluster_Terminate(t *testing.T) {
	ctx := context.Background()
	c := runCluster(t)

	require.NoError(t, c.Terminate(ctx))

	// The cluster has no container and no network any more.
	require.Empty(t, c.VMStorages())
	require.Empty(t, c.VMInserts())
	require.Empty(t, c.VMSelects())
	require.Nil(t, c.VMInsert())
	require.Nil(t, c.VMSelect())
	require.Nil(t, c.Network())

	_, err := c.InsertURL(ctx, "0")
	require.EqualError(t, err, "insert url: vminsert is not running")
	_, err = c.RemoteWriteURL(ctx, "0")
	require.EqualError(t, err, "remote write url: insert url: vminsert is not running")
	_, err = c.SelectURL(ctx, "0")
	require.EqualError(t, err, "select url: vmselect is not running")
	require.EqualError(t, c.ForceFlush(ctx), "force flush: no vmstorage is running")

	// Terminating it again does nothing.
	require.NoError(t, c.Terminate(ctx))
}

func TestCluster_Terminate_nil(t *testing.T) {
	var c *vmcluster.Cluster
	require.NoError(t, c.Terminate(context.Background()))
}

func TestRun_finalStorageNodes(t *testing.T) {
	// WithCmd replaces the generated list of two nodes. The insert probe
	// must wait for just the one storage node in the environment.
	c := runCluster(t,
		vmcluster.WithStorageNodes(2),
		vmcluster.WithVMInsertCustomizers(
			testcontainers.WithCmd("-envflag.enable"),
			testcontainers.WithEnv(map[string]string{"storageNode": "vmstorage-0:8400"}),
		),
	)
	require.Equal(t, "vmstorage-0:8400", flags(t, c.VMInsert(), vminsertHTTPPort)["-storageNode"])
}
