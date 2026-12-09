package vlselect

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
)

const insertDisableFlag = "insert.disable"

// WithStorageNodes sets the nodes vlselect sends the queries to, adding one
// "-storageNode" flag per address. vlselect sends every query to all the
// nodes and merges their results.
//
// Each address is the "host:port" of a node as vlselect reaches it, without a
// URL scheme, e.g. "vlstorage-0:9428" for a vlstorage node with the network
// alias "vlstorage-0" on the same Docker network. In a multi-level cluster
// setup, the addresses of a top-level vlselect node are those of lower-level
// vlselect nodes, e.g. "az1-vlselect:9428". vlselect talks to the nodes over
// HTTP. For HTTPS, pass the "-storageNode.tls" flag with
// [testcontainers.WithCmdArgs].
//
// The nodes must be reachable for Run to succeed, see [Run]. The option
// returns an error if no address is given, or if an address is empty or
// blank, has a URL scheme, or contains a comma, whitespace or a quote.
func WithStorageNodes(addrs ...string) testcontainers.CustomizeRequestOption {
	return cluster.WithStorageNodes(addrs...)
}
