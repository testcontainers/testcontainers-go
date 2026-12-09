package vmselect_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vminsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
)

func TestWithReplicationFactor(t *testing.T) {
	nw := vmtest.NewNetwork(t)

	storages := vmtest.StorageNodes{
		vmtest.RunVMStorage(t, nw, "vmstorage-0"),
		vmtest.RunVMStorage(t, nw, "vmstorage-1"),
	}
	insert := vmtest.RunVMInsert(t, nw, "vminsert",
		vminsert.WithStorageNodes("vmstorage-0:8400", "vmstorage-1:8400"),
		vminsert.WithReplicationFactor(2),
	)
	sel := vmtest.RunVMSelect(t, nw, "vmselect",
		vmselect.WithStorageNodes("vmstorage-0:8401", "vmstorage-1:8401"),
		vmselect.WithDedupMinScrapeInterval(5*time.Millisecond),
		vmselect.WithReplicationFactor(2),
	)

	got := vmtest.Flags(t, vmtest.URL(t, sel.HTTPEndpoint))
	require.Equal(t, "2", got["-replicationFactor"])
	require.Equal(t, "5ms", got["-dedup.minScrapeInterval"])

	vmtest.ImportPrometheus(t, vmtest.TenantURL(t, insert.InsertURL, "0"), "replication_test 1\n")

	// vminsert sends the two copies of the sample separately. Wait until
	// each storage node has its copy: one copy alone would not show that
	// vmselect deduplicates them.
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		for _, storage := range storages {
			page := vmtest.Get(collect, vmtest.URL(collect, storage.HTTPEndpoint)+"/metrics")
			require.GreaterOrEqual(collect, vmtest.MetricSum(page, "vm_vminsert_metrics_read_total"), 1.0)
		}
	})

	selectURL := vmtest.TenantURL(t, sel.SelectURL, "0")
	vmtest.FlushUntil(t, storages, func(collect *assert.CollectT) {
		series := vmtest.Export(collect, selectURL, "replication_test")
		require.Len(collect, series, 1)
		require.Equal(collect, []float64{1}, series[0].Values)
	})
}

func TestWithReplicationFactor_override(t *testing.T) {
	nw := vmtest.NewNetwork(t)
	vmtest.RunVMStorage(t, nw, "store")
	sel := vmtest.RunVMSelect(t, nw, "select",
		vmselect.WithStorageNodes("az/store:8401"),
		vmselect.WithReplicationFactor(2),
		testcontainers.WithCmdArgs("-replicationFactor=az:3"),
		vmselect.WithDedupMinScrapeInterval(30*time.Second),
		vmselect.WithReplicationFactor(1),
	)
	flags := vmtest.Flags(t, vmtest.URL(t, sel.HTTPEndpoint))
	require.Equal(t, "1", flags["-replicationFactor"])
	require.Equal(t, "30s", flags["-dedup.minScrapeInterval"])
}

func TestWithReplicationFactor_existingFlags(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, testcontainers.WithCmd("--replicationFactor", "4", "-other",
		"-replicationFactor=az:3", "--replicationFactor", "west:2,east:1",
		"--", "-replicationFactor=argument")(&req))
	require.NoError(t, vmselect.WithReplicationFactor(2)(&req))
	require.Equal(t, []string{
		"-other", "-replicationFactor=2",
		"--", "-replicationFactor=argument",
	}, req.Cmd)
}

func TestWithDedupMinScrapeInterval(t *testing.T) {
	c := runCluster(t, vmselect.WithDedupMinScrapeInterval(time.Minute))

	require.Equal(t, "1m0s", vmtest.Flags(t, vmtest.URL(t, c.sel.HTTPEndpoint))["-dedup.minScrapeInterval"])

	// Two samples of one series in the same one-minute interval: vmstorage
	// keeps both, and vmselect returns the last one. The intervals end on
	// whole minutes, so the samples are 20 and 30 seconds after one.
	ts := time.Now().Truncate(time.Minute).Add(-2*time.Minute + 20*time.Second)
	vmtest.ImportPrometheus(t, vmtest.TenantURL(t, c.insert.InsertURL, "0"),
		fmt.Sprintf("dedup_test 1 %d\ndedup_test 2 %d\n", ts.UnixMilli(), ts.Add(10*time.Second).UnixMilli()))

	selectURL := vmtest.TenantURL(t, c.sel.SelectURL, "0")
	vmtest.FlushUntil(t, c.storage, func(collect *assert.CollectT) {
		series := vmtest.Export(collect, selectURL, "dedup_test")
		require.Len(collect, series, 1)
		require.Equal(collect, []float64{2}, series[0].Values)
	})
}

func TestWithDisableCache(t *testing.T) {
	c := runCluster(t, vmselect.WithDisableCache())

	require.Equal(t, "true", vmtest.Flags(t, vmtest.URL(t, c.sel.HTTPEndpoint))["-search.disableCache"])

	insertURL := vmtest.TenantURL(t, c.insert.InsertURL, "0")
	selectURL := vmtest.TenantURL(t, c.sel.SelectURL, "0")

	// seriesCount returns the number of series of the test: the last value
	// of a range query that ends 10 minutes ago. vmselect answers such a
	// query from its response cache, if the cache is on and holds the range.
	now := time.Now().Truncate(time.Minute)
	seriesCount := func(t vmtest.TestingT) string {
		series := vmtest.QueryRange(t, selectURL, "count(cache_test)", now.Add(-time.Hour), now.Add(-10*time.Minute), time.Minute)
		require.Len(t, series, 1)
		require.NotEmpty(t, series[0].Values)

		return series[0].Values[len(series[0].Values)-1]
	}

	ts := now.Add(-30 * time.Minute).UnixMilli()
	vmtest.ImportPrometheus(t, insertURL, fmt.Sprintf("cache_test{series=\"a\"} 1 %d\n", ts))
	vmtest.FlushUntil(t, c.storage, func(collect *assert.CollectT) {
		require.Equal(collect, "1", seriesCount(collect))
	})

	// Without the cache, the query also returns the series that is
	// backfilled after its first response.
	vmtest.ImportPrometheus(t, insertURL, fmt.Sprintf("cache_test{series=\"b\"} 1 %d\n", ts))
	vmtest.FlushUntil(t, c.storage, func(collect *assert.CollectT) {
		require.Equal(collect, "2", seriesCount(collect))
	})
}
