package vlinsert

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
)

const selectDisableFlag = "select.disable"

// WithStorageNodes sets the nodes vlinsert sends the ingested logs to, adding
// one "-storageNode" flag per address. vlinsert spreads the logs across the
// nodes.
//
// Each address is the "host:port" of a node as vlinsert reaches it, without a
// URL scheme, e.g. "vlstorage-0:9428" for a vlstorage node with the network
// alias "vlstorage-0" on the same Docker network. In a multi-level cluster
// setup, the addresses of a top-level vlinsert node are those of lower-level
// vlinsert nodes, e.g. "az1-vlinsert:9428". vlinsert talks to the nodes over
// HTTP. For HTTPS, pass "-storageNode.tls" with [testcontainers.WithCmdArgs].
//
// The nodes don't need to be reachable when the container starts: vlinsert
// buffers the logs and retries sending them. The option returns an error if
// no address is given, or if an address is empty or blank, has a URL scheme,
// or contains a comma, whitespace or a quote.
func WithStorageNodes(addrs ...string) testcontainers.CustomizeRequestOption {
	return cluster.WithStorageNodes(addrs...)
}
