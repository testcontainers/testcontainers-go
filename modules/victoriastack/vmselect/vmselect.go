// Package vmselect provides a Testcontainers module for vmselect, the
// component of the cluster version of VictoriaMetrics that runs the queries
// (Prometheus querying API, with PromQL and MetricsQL) against its storage
// nodes.
//
// For a regular cluster, use the vmcluster package instead: it starts and
// wires all the VictoriaMetrics nodes for you. Use this package for custom
// topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/#multi-level-cluster-setup.
package vmselect

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the vmselect HTTP server, used for querying.
const httpPort = "8481/tcp"

// Container represents the vmselect container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vmselect container type, e.g. from the
// "victoriametrics/vmselect:v1.158.0-cluster" image.
//
// vmselect requires at least one storage node, which can be set with
// [WithStorageNodes], with a "-storageNode" flag passed via
// [testcontainers.WithCmdArgs], or with the "storageNode" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no storage node is configured or if a
// "-storageNode" item is empty or blank (e.g. from "-storageNode=" or a
// trailing comma): vmselect refuses to start with an empty address and
// cannot connect to a blank one.
//
// A storage node is either a vmstorage node, at port 8401, or, in a
// multi-level cluster setup, a lower-level vmselect node started with
// [WithClusterNativeListenAddr]. vmselect reaches its storage nodes from
// inside the container: attach it to their Docker network, e.g. with
// [network.WithNetwork], and use their network aliases.
//
// The container exposes the HTTP port 8481. vmselect reports healthy before
// it connects to its storage nodes, so Run waits until "/health" returns 200
// and the labels API of tenant 0 ("/select/0/prometheus/api/v1/labels")
// returns a successful response that is not partial, which shows that
// vmselect can query its storage nodes: start the storage nodes first. With a
// replication factor rf greater than 1 (see [WithReplicationFactor]), a
// response is not partial while up to rf-1 storage nodes are unreachable, so
// Run does not wait for all of them.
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
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort), vmnode.CompleteLabelsWait(httpPort)),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, cluster.RequireStorageNodes)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vmselect: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vmselect HTTP server, as reachable
// from the host, in the form "http://host:port". Use it for the "/health",
// "/metrics" and "/flags" pages, and [Container.SelectURL] for the querying
// APIs.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// SelectURL returns the base URL of the vmselect Prometheus querying API for
// the given tenant, as reachable from the host, in the form
// "http://host:port/select/<tenant>/prometheus". Append the path of a
// querying API to it, e.g. "/api/v1/query" or "/api/v1/export", or use it as
// the address of a Prometheus API client.
//
// The tenant is "<accountID>:<projectID>", e.g. "1:2", or "<accountID>" for
// the project 0 of the account. With "multitenant", a query reads all the
// tenants at once, and the series of the result get the "vm_account_id" and
// "vm_project_id" labels. If tenant is empty, the URL has no tenant
// ("http://host:port/select/prometheus") and the tenant is taken from the
// "AccountID" and "ProjectID" request headers. A missing header means 0.
// vmselect enables tenant headers by default ("-enableMultitenancyViaHeaders").
//
// A multitenant query can miss a tenant created after an earlier multitenant
// query: vmselect caches the list of tenants for 5 minutes
// ("-search.tenantCacheExpireDuration").
//
// "/api/v1/query" and "/api/v1/query_range" hide the samples of the last 30
// seconds by default ("-search.latencyOffset"): pass the "latency_offset=1ms"
// query argument, use [WithLatencyOffset], or read the data with
// "/api/v1/export" instead.
func (c *Container) SelectURL(ctx context.Context, tenant string) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("select url: %w", err)
	}

	return endpoint + "/select" + vmnode.TenantPath(tenant), nil
}
