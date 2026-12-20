// Package vlstorage provides a Testcontainers module for a standalone
// vlstorage node, the storage node of the cluster version of VictoriaLogs.
// For a regular cluster, use the vlcluster package, which starts and wires
// all the nodes. Use this package, together with vlinsert and vlselect, for
// other topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victorialogs/cluster/#multi-level-cluster-setup.
//
// VictoriaLogs has no separate vlstorage image: a node of the
// "victoriametrics/victoria-logs" image started without the "-storageNode"
// flag stores the logs it receives. It serves the HTTP API of a single-node
// VictoriaLogs on port 9428, together with the "/internal/insert" and
// "/internal/select/*" endpoints that the vlinsert and vlselect nodes use.
//
// The package does not create a network: attach the container to your own
// network, e.g. with network.WithNetwork([]string{"vlstorage-0"}, nw), and
// give its address to the vlinsert and vlselect nodes as "vlstorage-0:9428",
// without a URL scheme.
package vlstorage

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the VictoriaLogs HTTP server, used for ingestion,
// querying and the connections of the vlinsert and vlselect nodes.
const httpPort = "9428/tcp"

// Container represents the vlstorage container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vlstorage container type, from a
// VictoriaLogs image such as "victoriametrics/victoria-logs:v1.55.0".
//
// The container exposes the HTTP port 9428. Run waits until "/health" returns
// 200: VictoriaLogs opens its storage before it starts serving HTTP, so the
// node is then ready for ingestion and querying.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command in the order they are passed, and for scalar flags
// the last value wins. [testcontainers.WithCmd] replaces the flags set by the
// options passed before it.
//
// A node with the "-storageNode" flag forwards the logs and the queries to
// the listed nodes instead of storing the logs itself, also when the value of
// the flag is empty. Run therefore returns an error, before it creates the
// container, if the final command sets the flag or if, with
// "-envflag.enable", the environment does. Use the vlinsert and vlselect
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
		return c, fmt.Errorf("run vlstorage: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the HTTP API of the node as reachable
// from the host, in the form "http://host:port". It serves both ingestion
// (e.g. "/insert/jsonline") and querying with LogsQL (e.g.
// "/select/logsql/query"); a query sent to it returns only the logs stored on
// this node.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// ForceFlush makes the logs that have reached the node available for
// querying, by sending a POST request to its "/internal/force_flush"
// endpoint. Without it, new logs become searchable after about a second. One
// call is enough for the logs sent to the node directly: a query sent after
// ForceFlush returns sees them.
//
// ForceFlush does not reach the logs that a vlinsert node still buffers. For
// logs sent through a vlinsert node, call the ForceFlush of that node
// instead (see the vlinsert package): it sends its buffered logs to its
// storage nodes and then flushes them.
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
