package vmcluster

import (
	"fmt"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// options holds the settings used to build the cluster.
type options struct {
	storageNodes      int
	insertNodes       int
	selectNodes       int
	replicationFactor int // Zero leaves the upstream default in effect.

	// dedupMinScrapeInterval is set on the vmstorage and vmselect nodes.
	dedupMinScrapeInterval *time.Duration

	// Role defaults are applied before user customizers.
	vmstorageDefaults []testcontainers.ContainerCustomizer
	vminsertDefaults  []testcontainers.ContainerCustomizer
	vmselectDefaults  []testcontainers.ContainerCustomizer

	vmstorageCustomizers []testcontainers.ContainerCustomizer
	vminsertCustomizers  []testcontainers.ContainerCustomizer
	vmselectCustomizers  []testcontainers.ContainerCustomizer
}

func defaultOptions() options {
	return options{
		storageNodes: 1,
		insertNodes:  1,
		selectNodes:  1,
	}
}

// validate checks the settings that depend on more than one option.
func (o *options) validate() error {
	if o.replicationFactor > o.storageNodes {
		return fmt.Errorf("replication factor %d must not exceed the number of storage nodes %d", o.replicationFactor, o.storageNodes)
	}

	return nil
}

// Option is an option for the VictoriaMetrics cluster.
type Option func(*options) error

// WithStorageNodes sets the number of vmstorage nodes of the cluster. It
// defaults to 1 and must be at least 1. vminsert spreads the time series
// across the vmstorage nodes.
func WithStorageNodes(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("storage nodes must be at least 1, got %d", n)
		}

		o.storageNodes = n
		return nil
	}
}

// WithInsertNodes sets the number of vminsert nodes of the cluster, which all
// write to every vmstorage node. It defaults to 1 and must be at least 1. See
// [Cluster.VMInserts] for the containers, and [Cluster.InternalInsertURL] for
// the network alias they share.
func WithInsertNodes(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("insert nodes must be at least 1, got %d", n)
		}

		o.insertNodes = n
		return nil
	}
}

// WithSelectNodes sets the number of vmselect nodes of the cluster, which all
// query every vmstorage node. It defaults to 1 and must be at least 1. See
// [Cluster.VMSelects] for the containers, and [Cluster.InternalSelectURL] for
// the network alias they share.
func WithSelectNodes(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("select nodes must be at least 1, got %d", n)
		}

		o.selectNodes = n
		return nil
	}
}

// WithReplicationFactor sets the replication factor of the cluster: vminsert
// writes every sample to rf distinct vmstorage nodes, and vmselect returns
// complete responses while up to rf-1 of them are unavailable. It defaults to
// 1, must be at least 1 and must not exceed the number of vmstorage nodes
// (see [WithStorageNodes]).
//
// To merge replicated samples in query results, use [WithDedupMinScrapeInterval].
func WithReplicationFactor(rf int) Option {
	return func(o *options) error {
		if rf < 1 {
			return fmt.Errorf("replication factor must be at least 1, got %d", rf)
		}

		o.replicationFactor = rf
		return nil
	}
}

// WithRetentionPeriod sets the "-retentionPeriod" flag of every vmstorage
// node, e.g. "1d", "2w" or "1y". The value is a number with an optional
// suffix (s, h, d, w, M or y); without a suffix it is a number of months. The
// upstream default is "1M" (one month), and the minimum is one day: with a
// smaller value the vmstorage nodes exit at startup and Run returns an error.
// Samples older than the retention period are dropped on ingestion, while the
// ingestion request still succeeds. The option returns an error if the period
// is empty.
func WithRetentionPeriod(period string) Option {
	return func(o *options) error {
		if err := vmopt.ValidateRetentionPeriod(period); err != nil {
			return err
		}

		o.vmstorageDefaults = append(o.vmstorageDefaults, vmopt.WithRetentionPeriod(period))
		return nil
	}
}

// WithLatencyOffset sets the "-search.latencyOffset" flag of every vmselect
// node: "/api/v1/query" and "/api/v1/query_range" hide the samples newer than
// now-d. The upstream default is 30s; use 0 to stop hiding the freshly
// ingested samples. The option returns an error if d is negative.
func WithLatencyOffset(d time.Duration) Option {
	return func(o *options) error {
		if err := vmopt.ValidateLatencyOffset(d); err != nil {
			return err
		}

		o.vmselectDefaults = append(o.vmselectDefaults, vmopt.WithLatencyOffset(d))
		return nil
	}
}

// WithDedupMinScrapeInterval sets the "-dedup.minScrapeInterval" flag of
// every vmstorage and vmselect node, as recommended upstream: only the last
// sample of each series is kept in every interval of d. vmstorage removes the
// other samples from the stored data during background merges, and vmselect
// from the query results. Zero, the upstream default, disables
// deduplication. The option returns an error if d is negative.
func WithDedupMinScrapeInterval(d time.Duration) Option {
	return func(o *options) error {
		if err := vmopt.ValidateDedupMinScrapeInterval(d); err != nil {
			return err
		}

		o.dedupMinScrapeInterval = &d
		return nil
	}
}

// WithDisableCache sets the "-search.disableCache" flag of every vmselect
// node, which disables the caching of query responses. Use it when ingesting
// samples with historical timestamps (backfilling): a cached response does
// not include the samples ingested later into the time range it covers.
func WithDisableCache() Option {
	return withVMSelectDefault(vmopt.WithDisableCache())
}

// WithDisableRerouting sets the "-disableRerouting" flag of every vminsert
// node: vminsert no longer reroutes samples away from the vmstorage nodes
// that accept data slower than the others, so the slowest node limits the
// ingestion rate. A replication factor greater than 1 also disables rerouting
// around slow nodes. See also [WithDisableReroutingOnUnavailable].
func WithDisableRerouting() Option {
	return withVMInsertDefault(testcontainers.WithCmdArgs("-disableRerouting"))
}

// WithDisableReroutingOnUnavailable sets the "-disableReroutingOnUnavailable"
// flag of every vminsert node: vminsert no longer reroutes samples away from
// the unavailable vmstorage nodes, so the ingestion stops while a vmstorage
// node is unavailable. See also [WithDisableRerouting].
func WithDisableReroutingOnUnavailable() Option {
	return withVMInsertDefault(testcontainers.WithCmdArgs("-disableReroutingOnUnavailable"))
}

// WithVMStorageCustomizers adds customizers that are applied to every
// vmstorage container, after the module defaults. For example, use
// [testcontainers.WithCmdArgs] to pass additional flags.
//
// The same customizers are applied to every node of the role, so give a file
// to copy into the containers as a
// [testcontainers.ContainerFile.HostFilePath], not as a Reader: the first
// node reads it to the end, and the other nodes get an empty file. This also
// holds for [WithVMInsertCustomizers] and [WithVMSelectCustomizers].
func WithVMStorageCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vmstorageCustomizers = append(o.vmstorageCustomizers, customizers...)
		return nil
	}
}

// WithVMInsertCustomizers adds customizers that are applied to every vminsert
// container, after the module defaults, like [WithVMStorageCustomizers] for
// the vmstorage containers. The options of the vminsert package are
// customizers too: e.g. its WithRelabelConfigFile relabels the samples that
// the cluster ingests.
func WithVMInsertCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vminsertCustomizers = append(o.vminsertCustomizers, customizers...)
		return nil
	}
}

// WithVMSelectCustomizers adds customizers that are applied to every vmselect
// container, after the module defaults, like [WithVMStorageCustomizers] for
// the vmstorage containers.
func WithVMSelectCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vmselectCustomizers = append(o.vmselectCustomizers, customizers...)
		return nil
	}
}

// withVMInsertDefault returns an option adding c to the module defaults of
// every vminsert node.
func withVMInsertDefault(c testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vminsertDefaults = append(o.vminsertDefaults, c)
		return nil
	}
}

// withVMSelectDefault returns an option adding c to the module defaults of
// every vmselect node.
func withVMSelectDefault(c testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vmselectDefaults = append(o.vmselectDefaults, c)
		return nil
	}
}
