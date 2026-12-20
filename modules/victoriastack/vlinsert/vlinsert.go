// Package vlinsert provides a Testcontainers module for a standalone vlinsert
// node, the ingestion node of the cluster version of VictoriaLogs. For a
// regular cluster, use the vlcluster package, which starts and wires all the
// nodes. Use this package, together with vlstorage and vlselect, for other
// topologies, such as a multi-level cluster setup:
// https://docs.victoriametrics.com/victorialogs/cluster/#multi-level-cluster-setup.
//
// VictoriaLogs has no separate vlinsert image: a node of the
// "victoriametrics/victoria-logs" image started with the "-storageNode" flag
// forwards the logs it receives to the listed nodes, over HTTP on port 9428
// (their "/internal/insert" endpoint). A listed node is a vlstorage node or,
// in a multi-level cluster setup, a lower-level vlinsert node, which accepts
// "/internal/insert" requests like a vlstorage node does and forwards the
// logs to its own storage nodes.
//
// The package does not create a network: attach the container to your own
// network, e.g. with network.WithNetwork([]string{"vlinsert"}, nw), and give
// it the addresses that its storage nodes have on that network, e.g.
// "vlstorage-0:9428", without a URL scheme.
//
// The ingestion APIs are served below the base URL returned by
// [Container.HTTPEndpoint]:
//   - "/insert/jsonline": JSON lines ingestion, see [Container.JSONLineURL].
//   - "/insert/elasticsearch/_bulk": Elasticsearch bulk API ingestion.
//   - "/insert/loki/api/v1/push": Loki push API ingestion.
//   - "/insert/opentelemetry/v1/logs": OpenTelemetry logs ingestion, in the
//     protobuf encoding only.
//   - "/insert/native": the native protocol, which vlagent uses.
//
// The tenant of an ingestion request is selected with the "AccountID" and
// "ProjectID" HTTP headers. Without them, the request goes to the tenant
// 0:0. vlinsert sends the tenant to its storage nodes with every log entry,
// so it is kept through all the levels of a multi-level cluster setup.
package vlinsert

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the VictoriaLogs HTTP server, used for ingestion
// and for the traffic between the cluster nodes.
const httpPort = "9428/tcp"

// Container represents the vlinsert container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vlinsert container type, from a
// VictoriaLogs image such as "victoriametrics/victoria-logs:v1.55.0".
//
// vlinsert requires at least one storage node, which can be set with
// [WithStorageNodes], with a "-storageNode" flag passed via
// [testcontainers.WithCmdArgs], or with the "storageNode" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no storage node is configured, because
// VictoriaLogs would then store the logs locally, as a single-node server,
// or if a "-storageNode" item is empty or blank (e.g. from "-storageNode=" or
// a trailing comma), because VictoriaLogs cannot send logs to such an
// address.
//
// The container exposes the HTTP port 9428. Run waits until "/health" returns
// 200, which does not mean that the storage nodes are reachable: vlinsert
// buffers the logs it receives and retries sending them, so the storage nodes
// may start later.
//
// Run adds the "-select.disable" flag, which disables the "/select/*" and
// "/internal/select/*" endpoints, so the node only serves ingestion, like the
// vlinsert nodes of the vlcluster package. The "/internal/insert" endpoint
// stays enabled, so the node can be a storage node of a top-level vlinsert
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
		return c, fmt.Errorf("run vlinsert: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vlinsert HTTP API, as reachable
// from the host, in the form "http://host:port". Append the path of an
// ingestion API to it, e.g. "/insert/loki/api/v1/push". For JSON lines, use
// [Container.JSONLineURL].
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// JSONLineURL returns the URL of the JSON lines ingestion endpoint, as
// reachable from the host, in the form "http://host:port/insert/jsonline".
// The request body holds one JSON object per line; the "_msg_field",
// "_time_field" and "_stream_fields" query arguments select the message,
// timestamp and log stream fields.
//
// Do not send the body with the "application/x-www-form-urlencoded" or
// "multipart/form-data" content type, which some HTTP clients use by default:
// VictoriaLogs then parses the body as a form and stores nothing, while still
// responding with 200. Use e.g. "application/stream+json".
func (c *Container) JSONLineURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("json line url: %w", err)
	}

	return endpoint + "/insert/jsonline", nil
}

// ForceFlush makes the logs ingested through this node available for
// querying, by sending a POST request to its "/internal/force_flush"
// endpoint: vlinsert sends the logs it buffers to its storage nodes, and then
// forwards the request to each of them. A lower-level vlinsert node handles
// the request in the same way, so in a multi-level cluster setup a flush of
// the top-level vlinsert node reaches every vlstorage node below it. Without
// a flush, freshly ingested logs become searchable after a few seconds.
//
// One flush followed by one query is not reliable. vlinsert also sends its
// buffer by itself, about once a second, and the logs that are on their way
// to a storage node when the flush arrives can reach it after the flush: they
// become searchable about a second later. So call ForceFlush and the query
// together in a retry loop, e.g. inside [require.EventuallyWithT], until the
// logs appear.
//
// If the flush takes buffered logs and every storage node is down, the
// insert node retries delivery and the call can block. If the background
// sender already took that batch, the call can return 200 while delivery
// is still pending. Use a context with a deadline and query for the logs.
//
// [require.EventuallyWithT]: https://pkg.go.dev/github.com/stretchr/testify/require#EventuallyWithT
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
