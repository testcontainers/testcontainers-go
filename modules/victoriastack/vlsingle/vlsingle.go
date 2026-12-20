// Package vlsingle provides a Testcontainers module for single-node
// VictoriaLogs, a database for logs. It accepts logs over many protocols
// (JSON lines, Elasticsearch bulk API, Loki, OpenTelemetry, Datadog, Splunk,
// journald, syslog, etc.) and is queried with LogsQL.
//
// All the HTTP APIs are served on one port, below the base URL returned by
// [Container.HTTPEndpoint]:
//   - "/insert/jsonline": JSON lines ingestion, see [Container.JSONLineURL].
//   - "/insert/elasticsearch/_bulk": Elasticsearch bulk API ingestion.
//   - "/insert/loki/api/v1/push": Loki push API ingestion.
//   - "/insert/opentelemetry/v1/logs": OpenTelemetry logs ingestion, in the
//     protobuf encoding only.
//   - "/select/logsql/query": LogsQL querying.
//   - "/select/vmui/": the built-in web UI.
//
// The syslog listeners are off by default: they need their own flags and
// exposed ports, e.g. "-syslog.listenAddr.tcp=:5140" and "5140/tcp".
//
// The tenant of a request is selected with the "AccountID" and "ProjectID"
// HTTP headers, for ingestion and for querying alike. Without them, the
// request goes to the tenant 0:0.
//
// Freshly ingested logs are not searchable straight away: see
// [Container.ForceFlush].
package vlsingle

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the VictoriaLogs HTTP server, used both for
// ingestion and querying.
const httpPort = "9428/tcp"

// Container represents the single-node VictoriaLogs container type used in
// the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the single-node VictoriaLogs container type.
//
// The container exposes the HTTP port 9428. Run waits until "/health" returns
// 200: VictoriaLogs opens its storage before it starts serving HTTP, so the
// container is then ready for ingestion and querying.
//
// Module options and [testcontainers.WithCmdArgs] append their flags in the
// order they are passed. For scalar flags the last value wins.
// [testcontainers.WithCmd] replaces the flags set by earlier options.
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
		return c, fmt.Errorf("run vlsingle: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the VictoriaLogs HTTP API as reachable
// from the host, in the form "http://host:port". It serves both ingestion
// (e.g. "/insert/jsonline") and querying with LogsQL (e.g.
// "/select/logsql/query"). Containers on the same Docker network reach
// VictoriaLogs at "http://<alias>:9428" instead, with the network alias of
// this container.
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

// ForceFlush makes the logs ingested before the call available for querying,
// by sending a POST request to the "/internal/force_flush" endpoint. Without
// it, new logs become searchable after about a second. On a single node one
// call is enough: a query sent after ForceFlush returns sees these logs.
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
