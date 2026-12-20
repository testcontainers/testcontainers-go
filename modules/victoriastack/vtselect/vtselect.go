// Package vtselect provides a Testcontainers module for a standalone vtselect
// node, the querying node of the cluster version of VictoriaTraces. For a
// regular cluster, use the vtcluster package, which starts and wires all the
// nodes. Use this package, together with vtstorage and vtinsert, for other
// topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victoriatraces/cluster/#multi-level-cluster-setup.
//
// VictoriaTraces has no separate vtselect image: a node of the
// "victoriametrics/victoria-traces" image started with the "-storageNode"
// flag sends the queries it receives to the listed nodes, over HTTP on port
// 10428 (their "/internal/select/*" endpoints), and merges the results. A
// listed node is a vtstorage node or, in a multi-level cluster setup, a
// lower-level vtselect node, which serves "/internal/select/*" requests like
// a vtstorage node does, with the spans of its own storage nodes.
//
// The package does not create a network: attach the container to your own
// network, e.g. with network.WithNetwork([]string{"vtselect"}, nw), and give
// it the addresses that its storage nodes have on that network, e.g.
// "vtstorage-0:10428", without a URL scheme.
//
// The querying APIs are served below the base URL returned by
// [Container.HTTPEndpoint]:
//   - "/select/jaeger": the Jaeger querying API, e.g.
//     "/select/jaeger/api/services" and "/select/jaeger/api/traces/<trace_id>".
//   - "/select/tempo": the Tempo querying API, e.g. "/select/tempo/api/search".
//   - "/select/logsql/query": LogsQL querying, where every span is a log
//     entry, e.g. "trace_id:=<trace_id>".
//   - "/select/vmui/": the built-in web UI.
//
// The tenant of a query is selected with the "AccountID" and "ProjectID" HTTP
// headers. Without them, the query goes to the tenant 0:0. vtselect sends the
// tenant to its storage nodes with every query, so it is kept through all the
// levels of a multi-level cluster setup.
package vtselect

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

const (
	// httpPort is the port of the VictoriaTraces HTTP server, used for
	// querying and for the traffic between the cluster nodes.
	httpPort = "10428/tcp"
)

// Container represents the vtselect container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vtselect container type, from a
// VictoriaTraces image such as "victoriametrics/victoria-traces:v0.13.0".
//
// vtselect requires at least one storage node, which can be set with
// [WithStorageNodes], with a "-storageNode" flag passed via
// [testcontainers.WithCmdArgs], or with the "storageNode" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no storage node is configured, because
// VictoriaTraces would then query its own local storage, as a single-node
// server, or if a "-storageNode" item is empty or blank (e.g. from
// "-storageNode=" or a trailing comma), because VictoriaTraces cannot query
// such an address.
//
// The container exposes the HTTP port 10428. vtselect reports healthy before
// it reaches its storage nodes, so Run waits until "/health" returns 200 and
// the LogsQL query "/select/logsql/query?query=*&limit=1" returns 200: start
// the storage nodes first. The query fails with 502 while a storage node, or
// in a multi-level cluster setup a node below it, is unreachable; with the
// "-search.allowPartialResponse" flag, it succeeds as soon as one storage
// node is reachable.
//
// Run adds the "-insert.disable" flag, which disables the "/insert/*" and
// "/internal/insert" endpoints and the OTLP gRPC ingestion, so the node only
// serves queries, like the vtselect nodes of the vtcluster package. The
// "/internal/select/*" endpoints stay enabled, so the node can be a storage
// node of a top-level vtselect node. To also accept spans, pass
// "-insert.disable=false" with [testcontainers.WithCmdArgs]: the node then
// forwards them to its storage nodes, like a vtinsert node.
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
		return c, fmt.Errorf("run vtselect: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vtselect HTTP API, as reachable
// from the host, in the form "http://host:port". Append the path of a
// querying API to it, e.g. "/select/jaeger/api/services".
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}
