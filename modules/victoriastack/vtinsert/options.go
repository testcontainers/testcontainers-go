package vtinsert

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
)

const selectDisableFlag = "select.disable"

// WithStorageNodes sets the nodes vtinsert sends the ingested spans to,
// adding one "-storageNode" flag per address. vtinsert spreads the spans
// across the nodes by trace ID: all the spans of a trace go to one node,
// chosen by the hash of the trace ID.
//
// Each address is the "host:port" of a node as vtinsert reaches it, without a
// URL scheme, e.g. "vtstorage-0:10428" for a vtstorage node with the network
// alias "vtstorage-0" on the same Docker network. In a multi-level cluster
// setup, the addresses of a top-level vtinsert node are those of lower-level
// vtinsert nodes, e.g. "az1-vtinsert:10428". vtinsert talks to the nodes over
// HTTP. For HTTPS, pass "-storageNode.tls" with [testcontainers.WithCmdArgs].
//
// The nodes don't need to be reachable when the container starts: vtinsert
// buffers the spans and retries sending them. The option returns an error if
// no address is given, or if an address is empty or blank, has a URL scheme,
// or contains a comma, whitespace or a quote.
func WithStorageNodes(addrs ...string) testcontainers.CustomizeRequestOption {
	return cluster.WithStorageNodes(addrs...)
}
