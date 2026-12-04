package vmselect

import (
	"fmt"
	"strconv"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithStorageNodes sets the storage nodes vmselect queries, adding one
// "-storageNode" flag per address. Each address is "host:port" as reachable
// from the vmselect container, e.g. the network alias of the node in a
// shared Docker network:
//   - "vmstorage-0:8401" for a vmstorage node;
//   - "az1-vmselect:8401" for a lower-level vmselect node started with
//     [WithClusterNativeListenAddr](":8401"), in a multi-level cluster setup.
//
// Without a port, vmselect uses 8401. The storage nodes must be running
// before vmselect starts, because [Run] waits until vmselect can query them.
// The option returns an error if no address is given, or if an address is
// empty or blank, has a URL scheme (e.g. "http://"), or contains a comma,
// whitespace or a quote.
func WithStorageNodes(addrs ...string) testcontainers.CustomizeRequestOption {
	return cluster.WithStorageNodes(addrs...)
}

// WithReplicationFactor sets the "-replicationFactor" flag: the number of
// copies of every sample across the storage nodes, as written by a vminsert
// started with vminsert.WithReplicationFactor. vmselect then returns complete
// responses while up to rf-1 storage nodes are unavailable. Each call
// replaces all earlier replication factors, including per-group values.
// To merge replicated samples in query results, use [WithDedupMinScrapeInterval].
// The upstream default is 1. The option returns an error if rf is less than 1.
func WithReplicationFactor(rf int) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if rf < 1 {
			return fmt.Errorf("replication factor must be at least 1, got %d", rf)
		}

		req.Cmd = vmflag.Set(req.Cmd, "-replicationFactor", strconv.Itoa(rf))
		return nil
	}
}

// WithClusterNativeListenAddr sets the "-clusternativeListenAddr" flag: the
// TCP address vmselect listens on for the queries sent by top-level vmselect
// nodes, in a multi-level cluster setup. Use ":8401", the port vmstorage
// accepts queries from vmselect on: the node then looks like a vmstorage node
// to a top-level vmselect, whose "-storageNode" flag points at
// "<alias>:8401". The port is reachable from the containers of the same
// Docker network, and [Run] does not expose it to the host.
//
// The listener is disabled by default. The option returns an error if addr
// is empty.
func WithClusterNativeListenAddr(addr string) testcontainers.CustomizeRequestOption {
	return vmopt.WithClusterNativeListenAddr(addr)
}

// WithLatencyOffset sets the "-search.latencyOffset" flag: "/api/v1/query"
// and "/api/v1/query_range" hide the samples newer than now-d. The upstream
// default is 30s; use 0 to stop hiding the freshly ingested samples. The
// option returns an error if d is negative.
func WithLatencyOffset(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithLatencyOffset(d)
}

// WithDedupMinScrapeInterval sets the "-dedup.minScrapeInterval" flag:
// vmselect keeps only the last sample of each series in every interval of d
// in the query results. Set the same value on vmstorage, which removes the
// other samples from the stored data, as recommended upstream. Zero, the
// upstream default, disables deduplication. The option returns an error if d
// is negative. See
// https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/#deduplication.
func WithDedupMinScrapeInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithDedupMinScrapeInterval(d)
}

// WithDisableCache sets the "-search.disableCache" flag, which disables the
// caching of query responses. Use it when ingesting samples with historical
// timestamps (backfilling): a cached response does not include the samples
// ingested later into the time range it covers.
func WithDisableCache() testcontainers.CustomizeRequestOption {
	return vmopt.WithDisableCache()
}
