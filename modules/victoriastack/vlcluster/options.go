package vlcluster

import (
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// options holds the settings used to build the cluster.
type options struct {
	storageNodes int
	insertNodes  int
	selectNodes  int

	// Role defaults are applied before user customizers.
	vlstorageDefaults []testcontainers.ContainerCustomizer
	vlselectDefaults  []testcontainers.ContainerCustomizer

	vlstorageCustomizers []testcontainers.ContainerCustomizer
	vlinsertCustomizers  []testcontainers.ContainerCustomizer
	vlselectCustomizers  []testcontainers.ContainerCustomizer
}

func defaultOptions() options {
	return options{
		storageNodes: 1,
		insertNodes:  1,
		selectNodes:  1,
	}
}

// Option is an option for the VictoriaLogs cluster.
type Option func(*options) error

// WithStorageNodes sets the number of vlstorage nodes of the cluster. It
// defaults to 1 and must be at least 1.
//
// VictoriaLogs has no replication: vlinsert spreads the logs across the
// vlstorage nodes, and every log entry is stored on one of them. So a
// vlstorage node queried directly returns only a part of the logs.
func WithStorageNodes(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("storage nodes must be at least 1, got %d", n)
		}

		o.storageNodes = n
		return nil
	}
}

// WithInsertNodes sets the number of vlinsert nodes of the cluster, which all
// write to every vlstorage node. It defaults to 1 and must be at least 1. See
// [Cluster.VLInserts] for the containers, and [Cluster.InternalInsertEndpoint]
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

// WithSelectNodes sets the number of vlselect nodes of the cluster, which all
// query every vlstorage node. It defaults to 1 and must be at least 1. See
// [Cluster.VLSelects] for the containers, and [Cluster.InternalSelectEndpoint]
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

// WithRetentionPeriod sets the "-retentionPeriod" flag of every vlstorage
// node, e.g. "1d", "2w" or "1y". The value is a number with an optional
// suffix (s, h, d, w, M or y); without a suffix it is a number of months. The
// upstream default is "7d", and the minimum is one day: with a smaller value
// the vlstorage nodes exit at startup and Run returns an error. Logs older
// than the retention period are dropped on ingestion, while the ingestion
// request still succeeds. The option returns an error if the period is empty.
func WithRetentionPeriod(period string) Option {
	return func(o *options) error {
		if err := vmopt.ValidateRetentionPeriod(period); err != nil {
			return err
		}

		o.vlstorageDefaults = append(o.vlstorageDefaults, vmopt.WithRetentionPeriod(period))
		return nil
	}
}

// WithVLStorageCustomizers adds customizers that are applied to every
// vlstorage container, after the module defaults. For example, use
// [testcontainers.WithCmdArgs] to pass additional flags.
//
// The same customizers are applied to every node of the role, so give a file
// to copy into the containers as a
// [testcontainers.ContainerFile.HostFilePath], not as a Reader: the first
// node reads it to the end, and the other nodes get an empty file. This also
// holds for [WithVLInsertCustomizers] and [WithVLSelectCustomizers].
func WithVLStorageCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vlstorageCustomizers = append(o.vlstorageCustomizers, customizers...)
		return nil
	}
}

// WithVLInsertCustomizers adds customizers that are applied to every vlinsert
// container, after the module defaults, like [WithVLStorageCustomizers] for
// the vlstorage containers.
func WithVLInsertCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vlinsertCustomizers = append(o.vlinsertCustomizers, customizers...)
		return nil
	}
}

// WithVLSelectCustomizers adds customizers that are applied to every vlselect
// container, after the module defaults, like [WithVLStorageCustomizers] for
// the vlstorage containers.
func WithVLSelectCustomizers(customizers ...testcontainers.ContainerCustomizer) Option {
	return func(o *options) error {
		o.vlselectCustomizers = append(o.vlselectCustomizers, customizers...)
		return nil
	}
}
