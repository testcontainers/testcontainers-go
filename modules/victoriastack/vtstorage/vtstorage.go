// Package vtstorage provides a Testcontainers module for a standalone
// vtstorage node, the storage node of the cluster version of VictoriaTraces.
// For a regular cluster, use the vtcluster package, which starts and wires
// all the nodes. Use this package, together with vtinsert and vtselect, for
// other topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victoriatraces/cluster/#multi-level-cluster-setup.
//
// VictoriaTraces has no separate vtstorage image: a node of the
// "victoriametrics/victoria-traces" image started without the "-storageNode"
// flag stores the spans it receives and builds the trace ID index. It serves
// the HTTP API of a single-node VictoriaTraces on port 10428, together with
// the "/internal/insert" and "/internal/select/*" endpoints that the vtinsert
// and vtselect nodes use.
//
// The package does not create a network: attach the container to your own
// network, e.g. with network.WithNetwork([]string{"vtstorage-0"}, nw), and
// give its address to the vtinsert and vtselect nodes as "vtstorage-0:10428",
// without a URL scheme.
package vtstorage

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the VictoriaTraces HTTP server, used for ingestion,
// querying and the connections of the vtinsert and vtselect nodes.
const httpPort = "10428/tcp"

// Container represents the vtstorage container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vtstorage container type, from a
// VictoriaTraces image such as "victoriametrics/victoria-traces:v0.13.0".
//
// The container exposes the HTTP port 10428. Run waits until "/health"
// returns 200: VictoriaTraces opens its storage before it starts serving
// HTTP, so the node is then ready for ingestion and querying.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command in the order they are passed, and for scalar flags
// the last value wins. [testcontainers.WithCmd] replaces the flags set by the
// options passed before it.
//
// A node with the "-storageNode" flag forwards the spans and the queries to
// the listed nodes instead of storing the spans itself, also when the value
// of the flag is empty. Run therefore returns an error, before it creates the
// container, if the final command sets the flag or if, with
// "-envflag.enable", the environment does. Use the vtinsert and vtselect
// packages for such nodes.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 3+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, cluster.RejectStorageNodes)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vtstorage: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the HTTP API of the node as reachable
// from the host, in the form "http://host:port". It serves both ingestion
// (e.g. "/insert/opentelemetry/v1/traces") and querying (e.g.
// "/select/jaeger/api/services"); a query sent to it returns only the spans
// stored on this node.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// ForceFlush makes the spans that have reached the node available for
// querying, by sending a POST request to its "/internal/force_flush"
// endpoint. Without it, new spans become searchable after about a second. One
// call is enough for the spans sent to the node directly: a query sent after
// ForceFlush returns sees them, unless the latency offset of the queried node
// or the trace ID index (see [WithIndexFlushInterval]) still hides them.
//
// ForceFlush does not reach the spans that a vtinsert node still buffers. For
// spans sent through a vtinsert node, call the ForceFlush of that node
// instead (see the vtinsert package): it sends its buffered spans to its
// storage nodes and then flushes them.
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
