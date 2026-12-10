// Package vtinsert provides a Testcontainers module for a standalone vtinsert
// node, the ingestion node of the cluster version of VictoriaTraces. For a
// regular cluster, use the vtcluster package, which starts and wires all the
// nodes. Use this package, together with vtstorage and vtselect, for other
// topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victoriatraces/cluster/#multi-level-cluster-setup.
//
// VictoriaTraces has no separate vtinsert image: a node of the
// "victoriametrics/victoria-traces" image started with the "-storageNode"
// flag forwards the spans it receives to the listed nodes, over HTTP on port
// 10428 (their "/internal/insert" endpoint). A listed node is a vtstorage
// node or, in a multi-level cluster setup, a lower-level vtinsert node, which
// accepts "/internal/insert" requests like a vtstorage node does and forwards
// the spans to its own storage nodes.
//
// The package does not create a network: attach the container to your own
// network, e.g. with network.WithNetwork([]string{"vtinsert"}, nw), and give
// it the addresses that its storage nodes have on that network, e.g.
// "vtstorage-0:10428", without a URL scheme.
//
// The OpenTelemetry traces ingestion API is served at
// "/insert/opentelemetry/v1/traces", below the base URL returned by
// [Container.HTTPEndpoint]: see [Container.OTLPTracesURL].
//
// The tenant of an ingestion request is selected with the "AccountID" and
// "ProjectID" HTTP headers. Without them, the request goes to the tenant
// 0:0. vtinsert sends the tenant to its storage nodes with every span, so it
// is kept through all the levels of a multi-level cluster setup.
package vtinsert

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

const (
	// httpPort is the port of the VictoriaTraces HTTP server, used for
	// ingestion and for the traffic between the cluster nodes.
	httpPort = "10428/tcp"

	// otlpTracesPath is the path of the OTLP/HTTP traces ingestion endpoint.
	otlpTracesPath = "/insert/opentelemetry/v1/traces"
)

// Container represents the vtinsert container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vtinsert container type, from a
// VictoriaTraces image such as "victoriametrics/victoria-traces:v0.13.0".
//
// vtinsert requires at least one storage node, which can be set with
// [WithStorageNodes], with a "-storageNode" flag passed via
// [testcontainers.WithCmdArgs], or with the "storageNode" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no storage node is configured, because
// VictoriaTraces would then store the spans locally, as a single-node server,
// or if a "-storageNode" item is empty or blank (e.g. from "-storageNode=" or
// a trailing comma), because VictoriaTraces cannot send spans to such an
// address.
//
// The container exposes the HTTP port 10428. Run waits until "/health"
// returns 200, which does not mean that the storage nodes are reachable:
// vtinsert buffers the spans it receives and retries sending them, so the
// storage nodes may start later.
//
// Run adds the "-select.disable" flag, which disables the "/select/*" and
// "/internal/select/*" endpoints, so the node only serves ingestion, like the
// vtinsert nodes of the vtcluster package. The "/internal/insert" endpoint
// stays enabled, so the node can be a storage node of a top-level vtinsert
// node. To also serve queries, pass "-select.disable=false" with
// [testcontainers.WithCmdArgs].
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command after "-select.disable", in the order they are
// passed, so for scalar flags the last value wins, while array flags such as
// "-storageNode" accumulate. [testcontainers.WithCmd] replaces the flags set
// by the options passed before it, including "-select.disable".
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 4+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithCmdArgs("-"+selectDisableFlag),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, cluster.RequireStorageNodes)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vtinsert: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vtinsert HTTP API, as reachable
// from the host, in the form "http://host:port". For the OTLP/HTTP ingestion
// endpoint, use [Container.OTLPTracesURL].
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// OTLPTracesURL returns the URL of the OpenTelemetry (OTLP/HTTP) traces
// ingestion endpoint, as reachable from the host, in the form
// "http://host:port/insert/opentelemetry/v1/traces". The endpoint accepts
// protobuf ("Content-Type: application/x-protobuf") and JSON
// ("Content-Type: application/json") request bodies.
//
// The URL can be passed as is to an OpenTelemetry exporter that takes the
// full URL of the traces endpoint, e.g. with otlptracehttp.WithEndpointURL.
// An exporter that appends "/v1/traces" to a base URL itself, such as one
// configured with OTEL_EXPORTER_OTLP_ENDPOINT, needs the URL without that
// suffix.
func (c *Container) OTLPTracesURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("otlp traces url: %w", err)
	}

	return endpoint + otlpTracesPath, nil
}

// ForceFlush makes the spans ingested through this node available for
// querying, by sending a POST request to its "/internal/force_flush"
// endpoint: vtinsert sends the spans it buffers to its storage nodes, and
// then forwards the request to each of them. A lower-level vtinsert node
// handles the request in the same way, so in a multi-level cluster setup a
// flush of the top-level vtinsert node reaches every vtstorage node below it.
// Without a flush, freshly ingested spans become searchable after a few
// seconds.
//
// One flush followed by one query is not reliable. vtinsert also sends its
// buffer by itself, about once a second, and the spans that are on their way
// to a storage node when the flush arrives can reach it after the flush: they
// become searchable about a second later. So call ForceFlush and the query
// together in a retry loop, e.g. inside [require.EventuallyWithT], until the
// spans appear.
//
// A flush does not shorten the two other delays of fresh spans. By default,
// the searches of vtselect hide the spans of the last 30 seconds (see the
// WithLatencyOffset option of the vtselect package), and a trace can be
// looked up by its ID only after the vtstorage node that holds it has written
// it to the trace ID index, up to 20 seconds later (see the
// WithIndexFlushInterval option of the vtstorage package).
//
// If the flush takes buffered spans and every storage node is down, the
// insert node retries delivery and the call can block. If the background
// sender already took that batch, the call can return 200 while delivery
// is still pending. Use a context with a deadline and query for the spans.
//
// [require.EventuallyWithT]: https://pkg.go.dev/github.com/stretchr/testify/require#EventuallyWithT
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
