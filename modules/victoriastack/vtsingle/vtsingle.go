// Package vtsingle provides a Testcontainers module for single-node
// VictoriaTraces, a database for traces. It accepts OpenTelemetry traces and
// is queried with the Jaeger and Tempo APIs and with LogsQL.
//
// All the HTTP APIs are served on one port, below the base URL returned by
// [Container.HTTPEndpoint]:
//   - "/insert/opentelemetry/v1/traces": OpenTelemetry traces ingestion, see
//     [Container.OTLPTracesURL].
//   - "/select/jaeger": the Jaeger querying API, e.g.
//     "/select/jaeger/api/services" and "/select/jaeger/api/traces/<trace_id>".
//   - "/select/tempo": the Tempo querying API, e.g. "/select/tempo/api/search".
//   - "/select/logsql/query": LogsQL querying, where every span is a log
//     entry, e.g. "trace_id:=<trace_id>".
//   - "/select/vmui/": the built-in web UI.
//
// The OTLP gRPC listener is off by default: it needs its own flag and exposed
// port, e.g. "-otlpGRPCListenAddr=:4317" and "4317/tcp".
//
// The tenant of a request is selected with the "AccountID" and "ProjectID"
// HTTP headers, for ingestion and for querying alike. Without them, the
// request goes to the tenant 0:0.
//
// Freshly ingested spans are not searchable straight away: see
// [Container.ForceFlush], [WithLatencyOffset] and [WithIndexFlushInterval].
package vtsingle

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

// httpPort is the port of the VictoriaTraces HTTP server, used both for
// ingestion and querying.
const httpPort = "10428/tcp"

// Container represents the single-node VictoriaTraces container type used in
// the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the single-node VictoriaTraces container type.
//
// The container exposes the HTTP port 10428. Run waits until "/health"
// returns 200: VictoriaTraces opens its storage before it starts serving
// HTTP, so the container is then ready for ingestion and querying.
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
		return c, fmt.Errorf("run vtsingle: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the VictoriaTraces HTTP API as
// reachable from the host, in the form "http://host:port". It serves both
// ingestion (e.g. "/insert/opentelemetry/v1/traces") and querying (e.g.
// "/select/jaeger/api/services"). Containers on the same Docker network reach
// VictoriaTraces at "http://<alias>:10428" instead, with the network alias of
// this container.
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

	return endpoint + "/insert/opentelemetry/v1/traces", nil
}

// ForceFlush makes the spans ingested before the call available for
// querying, by sending a POST request to the "/internal/force_flush"
// endpoint. Without it, new spans become searchable after about a second. On
// a single node one call is enough: a query sent after ForceFlush returns
// sees these spans, unless one of the two delays below hides them.
//
// A flush does not shorten two other delays. The Jaeger and Tempo searches
// and the LogsQL queries hide the spans whose timestamps are within the last
// "-search.latencyOffset" (30s by default, see [WithLatencyOffset]). And a
// trace can be looked up by its ID only once it is in the trace ID index,
// where VictoriaTraces writes it after up to "-insert.indexFlushInterval"
// (20s by default, see [WithIndexFlushInterval]): retry the lookup, with a
// ForceFlush before each attempt, until the trace is found.
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
