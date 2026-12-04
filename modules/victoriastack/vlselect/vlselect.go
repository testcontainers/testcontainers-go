// Package vlselect provides a Testcontainers module for a standalone vlselect
// node, the querying node of the cluster version of VictoriaLogs. For a
// regular cluster, use the vlcluster package, which starts and wires all the
// nodes. Use this package, together with vlstorage and vlinsert, for other
// topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victorialogs/cluster/#multi-level-cluster-setup.
//
// VictoriaLogs has no separate vlselect image: a node of the
// "victoriametrics/victoria-logs" image started with the "-storageNode" flag
// sends the queries it receives to the listed nodes, over HTTP on port 9428
// (their "/internal/select/*" endpoints), and merges the results. A listed
// node is a vlstorage node or, in a multi-level cluster setup, a lower-level
// vlselect node, which serves "/internal/select/*" requests like a vlstorage
// node does, with the logs of its own storage nodes.
//
// The package does not create a network: attach the container to your own
// network, e.g. with network.WithNetwork([]string{"vlselect"}, nw), and give
// it the addresses that its storage nodes have on that network, e.g.
// "vlstorage-0:9428", without a URL scheme.
//
// The querying APIs are served below the base URL returned by
// [Container.HTTPEndpoint]:
//   - "/select/logsql/query": LogsQL querying.
//   - "/select/vmui/": the built-in web UI.
//
// The tenant of a query is selected with the "AccountID" and "ProjectID" HTTP
// headers. Without them, the query goes to the tenant 0:0. vlselect sends the
// tenant to its storage nodes with every query, so it is kept through all the
// levels of a multi-level cluster setup.
package vlselect

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

const (
	// httpPort is the port of the VictoriaLogs HTTP server, used for querying
	// and for the traffic between the cluster nodes.
	httpPort = "9428/tcp"
)

// Container represents the vlselect container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vlselect container type, from a
// VictoriaLogs image such as "victoriametrics/victoria-logs:v1.55.0".
//
// vlselect requires at least one storage node, which can be set with
// [WithStorageNodes], with a "-storageNode" flag passed via
// [testcontainers.WithCmdArgs], or with the "storageNode" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no storage node is configured, because
// VictoriaLogs would then query its own local storage, as a single-node
// server, or if a "-storageNode" item is empty or blank (e.g. from
// "-storageNode=" or a trailing comma), because VictoriaLogs cannot query
// such an address.
//
// The container exposes the HTTP port 9428. vlselect reports healthy before
// it reaches its storage nodes, so Run waits until "/health" returns 200 and
// the LogsQL query "/select/logsql/query?query=*&limit=1" returns 200: start
// the storage nodes first. The query fails with 502 while a storage node, or
// in a multi-level cluster setup a node below it, is unreachable; with the
// "-search.allowPartialResponse" flag, it succeeds as soon as one storage
// node is reachable.
//
// Run adds the "-insert.disable" flag, which disables the "/insert/*" and
// "/internal/insert" endpoints, so the node only serves queries, like the
// vlselect nodes of the vlcluster package. The "/internal/select/*" endpoints
// stay enabled, so the node can be a storage node of a top-level vlselect
// node. To also accept logs, pass "-insert.disable=false" with
// [testcontainers.WithCmdArgs]: the node then forwards them to its storage
// nodes, like a vlinsert node.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command after "-insert.disable", in the order they are
// passed, so for scalar flags the last value wins, while array flags such as
// "-storageNode" accumulate. [testcontainers.WithCmd] replaces the flags set
// by the options passed before it, including "-insert.disable".
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 4+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithCmdArgs("-"+insertDisableFlag),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort), vmnode.LogsQLProbeWait(httpPort)),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, cluster.RequireStorageNodes)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vlselect: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vlselect HTTP API, as reachable
// from the host, in the form "http://host:port". Append the path of a
// querying API to it, e.g. "/select/logsql/query".
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}
