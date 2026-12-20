// Package vmstorage provides a Testcontainers module for vmstorage, the
// storage node of the cluster version of VictoriaMetrics. vminsert nodes send
// it the ingested samples on port 8400, and vmselect nodes query it on port
// 8401.
//
// For a regular cluster, use the vmcluster package, which starts and wires
// all the nodes. Use this package, together with vminsert and vmselect, for
// other topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/#multi-level-cluster-setup.
package vmstorage

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the vmstorage HTTP server (health, metrics, force
// flush).
const httpPort = "8482/tcp"

// Container represents the vmstorage container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vmstorage container type, e.g. from the
// "victoriametrics/vmstorage:v1.158.0-cluster" image.
//
// The container exposes the HTTP port 8482. Run waits until "/health" returns
// 200.
//
// The ports 8400 and 8401, on which vmstorage accepts the connections of the
// vminsert and vmselect nodes (the "-vminsertAddr" and "-vmselectAddr"
// flags), are not exposed to the host. Attach the container to a Docker
// network with a network alias, e.g. with [network.WithNetwork], and give
// "<alias>:8400" to vminsert and "<alias>:8401" to vmselect as the storage
// node address.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command in the order they are passed to Run, so for scalar
// flags the last value wins. [testcontainers.WithCmd] replaces the flags set
// by the options passed before it.
//
// [network.WithNetwork]: https://pkg.go.dev/github.com/testcontainers/testcontainers-go/network#WithNetwork
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 2+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	)
	moduleOpts = append(moduleOpts, opts...)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vmstorage: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vmstorage HTTP server as reachable
// from the host, in the form "http://host:port". The server has no ingestion
// or querying API, which vminsert and vmselect provide: it serves service
// endpoints such as "/metrics", "/flags" and "/internal/force_flush".
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// ForceFlush makes the samples that the node has received so far available
// for querying, by sending a POST request to its "/internal/force_flush"
// endpoint. Without a flush, new samples can take a few seconds to become
// searchable.
//
// One call is not always enough: vminsert sends the samples to its storage
// nodes in the background, about every 200ms, so a flush right after an
// insert request can come too early. Call ForceFlush together with the query
// in a retry loop, e.g. inside [require.EventuallyWithT], until the samples
// appear. The "/api/v1/query" and "/api/v1/query_range" endpoints of vmselect
// also hide the samples newer than 30 seconds by default (its
// "-search.latencyOffset" flag).
//
// [require.EventuallyWithT]: https://pkg.go.dev/github.com/stretchr/testify/require#EventuallyWithT
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
