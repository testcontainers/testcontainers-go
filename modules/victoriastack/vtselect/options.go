package vtselect

import (
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const insertDisableFlag = "insert.disable"

// WithStorageNodes sets the nodes vtselect sends the queries to, adding one
// "-storageNode" flag per address. vtselect sends every query to all the
// nodes and merges their results.
//
// Each address is the "host:port" of a node as vtselect reaches it, without a
// URL scheme, e.g. "vtstorage-0:10428" for a vtstorage node with the network
// alias "vtstorage-0" on the same Docker network. In a multi-level cluster
// setup, the addresses of a top-level vtselect node are those of lower-level
// vtselect nodes, e.g. "az1-vtselect:10428". vtselect talks to the nodes over
// HTTP. For HTTPS, pass the "-storageNode.tls" flag with
// [testcontainers.WithCmdArgs].
//
// The nodes must be reachable for Run to succeed, see [Run]. The option
// returns an error if no address is given, or if an address is empty or
// blank, has a URL scheme, or contains a comma, whitespace or a quote.
func WithStorageNodes(addrs ...string) testcontainers.CustomizeRequestOption {
	return cluster.WithStorageNodes(addrs...)
}

// WithLatencyOffset sets the "-search.latencyOffset" flag: the Jaeger and
// Tempo searches (e.g. "/select/jaeger/api/traces?service=<name>") and the
// LogsQL queries hide the spans whose timestamps are within the last d. The
// upstream default is 30s. With 0, a span is searchable as soon as it is
// flushed. A LogsQL query can also skip the offset with the
// "disable_latency_offset=1" query argument. Looking up a trace by its ID
// does not depend on the offset.
//
// The offset is applied by the vtselect node that receives the query from the
// client: in a multi-level cluster setup, set it on the top-level vtselect
// node. The option returns an error if d is negative.
func WithLatencyOffset(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithLatencyOffset(d)
}
