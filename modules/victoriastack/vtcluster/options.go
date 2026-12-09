package vtcluster

import (
	"fmt"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// options holds the settings used to build the cluster.
type options struct {
	storageNodes int
	insertNodes  int
	selectNodes  int

	// Role defaults are applied before user customizers.
	vtstorageDefaults []testcontainers.ContainerCustomizer
	vtselectDefaults  []testcontainers.ContainerCustomizer

	vtstorageCustomizers []testcontainers.ContainerCustomizer
	vtinsertCustomizers  []testcontainers.ContainerCustomizer
	vtselectCustomizers  []testcontainers.ContainerCustomizer
}

func defaultOptions() options {
	return options{
		storageNodes: 1,
		insertNodes:  1,
		selectNodes:  1,
	}
}

// Option is an option for the VictoriaTraces cluster.
type Option func(*options) error

// WithStorageNodes sets the number of vtstorage nodes of the cluster. It
// defaults to 1 and must be at least 1.
//
// VictoriaTraces has no replication: vtinsert sends all the spans of a trace
// to one vtstorage node, chosen by the trace ID. So a vtstorage node queried
// directly returns only a part of the traces.
func WithStorageNodes(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("storage nodes must be at least 1, got %d", n)
		}

		o.storageNodes = n
		return nil
	}
}

// WithInsertNodes sets the number of vtinsert nodes of the cluster, which all
// write to every vtstorage node. It defaults to 1 and must be at least 1. See
// [Cluster.VTInserts] for the containers, and [Cluster.InternalInsertEndpoint]
// for the network alias they share.
func WithInsertNodes(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("insert nodes must be at least 1, got %d", n)
		}

		o.insertNodes = n
		return nil
	}
}

// WithSelectNodes sets the number of vtselect nodes of the cluster, which all
// query every vtstorage node. It defaults to 1 and must be at least 1. See
// [Cluster.VTSelects] for the containers, and [Cluster.InternalSelectEndpoint]
// for the network alias they share.
func WithSelectNodes(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("select nodes must be at least 1, got %d", n)
		}

		o.selectNodes = n
		return nil
	}
}

// WithRetentionPeriod sets the "-retentionPeriod" flag of every vtstorage
// node, e.g. "1d", "2w" or "1y". The value is a number with an optional
// suffix (s, h, d, w, M or y); without a suffix it is a number of months. The
// upstream default is "7d", and the minimum is one day: with a smaller value
// the vtstorage nodes exit at startup and Run returns an error. Spans older
// than the retention period are dropped on ingestion, while the ingestion
// request still succeeds. The option returns an error if the period is empty.
func WithRetentionPeriod(period string) Option {
	return func(o *options) error {
		if err := vmopt.ValidateRetentionPeriod(period); err != nil {
			return err
		}

		o.vtstorageDefaults = append(o.vtstorageDefaults, vmopt.WithRetentionPeriod(period))
		return nil
	}
}

// WithLatencyOffset sets the "-search.latencyOffset" flag of every vtselect
// node: the Jaeger and Tempo searches (e.g.
// "/select/jaeger/api/traces?service=<name>") and the LogsQL queries hide the
// spans whose timestamps are within the last d. The upstream default is 30s.
// With 0, a span is searchable as soon as it is flushed, see
// [Cluster.ForceFlush]. A LogsQL query can also skip the offset with the
// "disable_latency_offset=1" query argument. Looking up a trace by its ID
// does not depend on the offset. The option returns an error if d is
// negative.
func WithLatencyOffset(d time.Duration) Option {
	return func(o *options) error {
		if err := vmopt.ValidateLatencyOffset(d); err != nil {
			return err
		}

		o.vtselectDefaults = append(o.vtselectDefaults, vmopt.WithLatencyOffset(d))
		return nil
	}
}

// WithIndexFlushInterval sets the "-insert.indexFlushInterval" flag of every
// vtstorage node: how long, at most, a new trace ID waits before it is
// written to the trace ID index. Until then, looking up the trace by its ID
// returns 404 Not Found with the Jaeger API
// ("/select/jaeger/api/traces/<trace_id>") and 200 OK with empty "batches"
// with the Tempo API ("/select/tempo/api/traces/<trace_id>"). The upstream
// default is 20s. With one second, a trace is available by its ID within a
// few seconds. The option returns an error if d is not positive.
//
// The vtstorage nodes build the index, so the flag is not set on the vtinsert
// nodes, where it has no effect.
func WithIndexFlushInterval(d time.Duration) Option {
	return func(o *options) error {
		if err := vmopt.ValidateIndexFlushInterval(d); err != nil {
			return err
		}

		o.vtstorageDefaults = append(o.vtstorageDefaults, vmopt.WithIndexFlushInterval(d))
		return nil
	}
}

// WithVTStorageCustomizers adds customizers that are applied to every
// vtstorage container, after the module defaults. For example, use
// [testcontainers.WithCmdArgs] to pass additional flags.
//
// The same customizers are applied to every node of the role, so give a file
// to copy into the containers as a
// [testcontainers.ContainerFile.HostFilePath], not as a Reader: the first
// node reads it to the end, and the other nodes get an empty file. This also
// holds for [WithVTInsertCustomizers] and [WithVTSelectCustomizers].
func WithVTStorageCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vtstorageCustomizers = append(o.vtstorageCustomizers, customizers...)
		return nil
	}
}

// WithVTInsertCustomizers adds customizers that are applied to every vtinsert
// container, after the module defaults, like [WithVTStorageCustomizers] for
// the vtstorage containers.
func WithVTInsertCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vtinsertCustomizers = append(o.vtinsertCustomizers, customizers...)
		return nil
	}
}

// WithVTSelectCustomizers adds customizers that are applied to every vtselect
// container, after the module defaults, like [WithVTStorageCustomizers] for
// the vtstorage containers.
func WithVTSelectCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vtselectCustomizers = append(o.vtselectCustomizers, customizers...)
		return nil
	}
}
