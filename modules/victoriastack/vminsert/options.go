package vminsert

import (
	"fmt"
	"io"
	"strconv"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithStorageNodes sets the storage nodes vminsert spreads the ingested data
// across, adding one "-storageNode" flag per address. Each address is
// "host:port" as reachable from the vminsert container, e.g. the network
// alias of the node in a shared Docker network:
//   - "vmstorage-0:8400" for a vmstorage node;
//   - "az1-vminsert:8400" for a lower-level vminsert node started with
//     [WithClusterNativeListenAddr](":8400"), in a multi-level cluster setup.
//
// Without a port, vminsert uses 8400. The storage nodes must be running
// before vminsert starts, because [Run] waits until vminsert has connected to
// all of them. The option returns an error if no address is given, or if an
// address is empty or blank, has a URL scheme (e.g. "http://"), or contains a
// comma, whitespace or a quote.
func WithStorageNodes(addrs ...string) testcontainers.CustomizeRequestOption {
	return cluster.WithStorageNodes(addrs...)
}

// WithReplicationFactor sets the "-replicationFactor" flag: vminsert writes
// every sample to rf distinct storage nodes. The upstream default is 1. The
// vmselect nodes that read the data need the same replication factor.
// To merge replicated samples in query results, also configure
// vmselect.WithDedupMinScrapeInterval. The option returns an error if rf is less than 1.
func WithReplicationFactor(rf int) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if rf < 1 {
			return fmt.Errorf("replication factor must be at least 1, got %d", rf)
		}

		return testcontainers.WithCmdArgs("-replicationFactor=" + strconv.Itoa(rf))(req)
	}
}

// WithClusterNativeListenAddr sets the "-clusternativeListenAddr" flag: the
// TCP address vminsert listens on for the data sent by top-level vminsert
// nodes, in a multi-level cluster setup. Use ":8400", the port vmstorage
// accepts data from vminsert on: the node then looks like a vmstorage node to
// a top-level vminsert, whose "-storageNode" flag points at "<alias>:8400".
// The port is reachable from the containers of the same Docker network, and
// [Run] does not expose it to the host.
//
// The listener is disabled by default. The option returns an error if addr
// is empty.
func WithClusterNativeListenAddr(addr string) testcontainers.CustomizeRequestOption {
	return vmopt.WithClusterNativeListenAddr(addr)
}

// WithDisableRerouting sets the "-disableRerouting" flag: vminsert no longer
// reroutes samples away from the storage nodes that accept data slower than
// the others, so the slowest node limits the ingestion rate. A replication
// factor greater than 1 also disables rerouting around slow nodes. See also
// [WithDisableReroutingOnUnavailable].
func WithDisableRerouting() testcontainers.CustomizeRequestOption {
	return testcontainers.WithCmdArgs("-disableRerouting")
}

// WithDisableReroutingOnUnavailable sets the "-disableReroutingOnUnavailable"
// flag: vminsert no longer reroutes samples away from the unavailable storage
// nodes, so the ingestion stops while a storage node is unavailable. See also
// [WithDisableRerouting].
func WithDisableReroutingOnUnavailable() testcontainers.CustomizeRequestOption {
	return testcontainers.WithCmdArgs("-disableReroutingOnUnavailable")
}

// WithRelabelConfig copies the relabeling rules read from r to
// "/etc/victoriametrics/relabel.yml" inside the container and sets the
// "-relabelConfig" flag, which applies them to all the ingested samples. The
// rules are a list of Prometheus-compatible relabel_configs entries, with the
// VictoriaMetrics extensions, e.g.:
//
//	# Drop the samples that have the label env="dev".
//	- action: drop
//	  source_labels: [env]
//	  regex: dev
//
// See https://docs.victoriametrics.com/victoriametrics/relabeling/. If the
// rules are not valid, vminsert exits at startup and [Run] returns an error.
// The option returns an error if r is nil.
func WithRelabelConfig(r io.Reader) testcontainers.CustomizeRequestOption {
	return vmopt.WithRelabelConfig(r)
}

// WithRelabelConfigFile is [WithRelabelConfig] for a rules file located at
// path on the host. The path must point to a regular file.
func WithRelabelConfigFile(path string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRelabelConfigFile(path)
}
