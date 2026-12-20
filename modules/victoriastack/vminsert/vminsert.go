// Package vminsert provides a Testcontainers module for vminsert, the
// component of the cluster version of VictoriaMetrics that accepts the
// ingested data (Prometheus remote write, the Prometheus text exposition
// format, InfluxDB line protocol, OpenTelemetry, etc.) and spreads it across
// its storage nodes.
//
// For a regular cluster, use the vmcluster package instead: it starts and
// wires all the VictoriaMetrics nodes for you. Use this package for custom
// topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/#multi-level-cluster-setup.
package vminsert

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the vminsert HTTP server, used for ingestion.
const httpPort = "8480/tcp"

// Container represents the vminsert container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vminsert container type, e.g. from the
// "victoriametrics/vminsert:v1.158.0-cluster" image.
//
// vminsert requires at least one storage node, which can be set with
// [WithStorageNodes], with a "-storageNode" flag passed via
// [testcontainers.WithCmdArgs], or with the "storageNode" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no storage node is configured or if a
// "-storageNode" item is empty or blank (e.g. from "-storageNode=" or a
// trailing comma): vminsert refuses to start with an empty address and
// cannot connect to a blank one.
//
// A storage node is either a vmstorage node, at port 8400, or, in a
// multi-level cluster setup, a lower-level vminsert node started with
// [WithClusterNativeListenAddr]. vminsert reaches its storage nodes from
// inside the container: attach it to their Docker network, e.g. with
// [network.WithNetwork], and use their network aliases.
//
// The container exposes the HTTP port 8480. vminsert reports healthy before
// it connects to its storage nodes, so Run waits until "/health" returns 200
// and "/metrics" shows that vminsert has connected to every configured
// storage node: start the storage nodes first.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command in the order they are passed to Run, so for scalar
// flags the last value wins, while array flags such as "-storageNode"
// accumulate. [testcontainers.WithCmd] replaces the flags set by the options
// passed before it.
//
// [network.WithNetwork]: https://pkg.go.dev/github.com/testcontainers/testcontainers-go/network#WithNetwork
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 3+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort), vmnode.StorageNodesReachableWait(httpPort)),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, cluster.RequireStorageNodes)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vminsert: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vminsert HTTP server, as reachable
// from the host, in the form "http://host:port". Use it for the "/health",
// "/metrics" and "/flags" pages, and [Container.InsertURL] for the ingestion
// APIs.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// InsertURL returns the base URL of the vminsert Prometheus API for the given
// tenant, as reachable from the host, in the form
// "http://host:port/insert/<tenant>/prometheus". Append the path of an
// ingestion API to it, e.g. "/api/v1/import/prometheus" or "/api/v1/write".
//
// The tenant is "<accountID>:<projectID>", e.g. "1:2", or "<accountID>" for
// the project 0 of the account. With "multitenant", the tenant of each sample
// is taken from its "vm_account_id" and "vm_project_id" labels. If tenant is
// empty, the URL has no tenant ("http://host:port/insert/prometheus") and
// the tenant is taken from the "AccountID" and "ProjectID" request headers.
// A missing label or header means 0. vminsert enables tenant headers by
// default ("-enableMultitenancyViaHeaders").
func (c *Container) InsertURL(ctx context.Context, tenant string) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("insert url: %w", err)
	}

	return endpoint + "/insert" + vmnode.TenantPath(tenant), nil
}

// RemoteWriteURL returns the URL of the Prometheus remote write endpoint of
// vminsert for the given tenant, as reachable from the host, in the form
// "http://host:port/insert/<tenant>/prometheus/api/v1/write". See
// [Container.InsertURL] for the forms of tenant.
func (c *Container) RemoteWriteURL(ctx context.Context, tenant string) (string, error) {
	insertURL, err := c.InsertURL(ctx, tenant)
	if err != nil {
		return "", fmt.Errorf("remote write url: %w", err)
	}

	return insertURL + "/api/v1/write", nil
}
