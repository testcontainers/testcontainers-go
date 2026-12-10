// Package vtagent provides a Testcontainers module for vtagent, the
// VictoriaTraces agent. vtagent accepts OpenTelemetry spans over OTLP/HTTP
// and forwards them, as OTLP/HTTP protobuf, to one or more VictoriaTraces
// instances, single-node or cluster.
//
// Useful paths relative to [Container.HTTPEndpoint]:
//   - "/insert/opentelemetry/v1/traces": OTLP/HTTP traces ingestion (see
//     [Container.OTLPTracesURL]);
//   - "/metrics": the vtagent metrics, e.g.
//     "vtagent_remotewrite_requests_total", which counts the requests to each
//     remote write URL by status code ("2XX" for every successful one).
//
// vtagent has no query API, and it answers an ingestion request before it
// forwards the spans, which can take a second or more. In tests, read the
// spans back from VictoriaTraces, and poll it until the spans arrive.
package vtagent

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const (
	// httpPort is the port of the vtagent HTTP server, used both for
	// ingestion and for the introspection API.
	httpPort = "10429/tcp"

	// otlpTracesPath is the path of the OTLP/HTTP traces ingestion endpoint.
	otlpTracesPath = "/insert/opentelemetry/v1/traces"
)

// Container represents the vtagent container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vtagent container type.
//
// vtagent requires at least one remote write URL, which can be set with
// [WithRemoteWriteURL], with a "-remoteWrite.url" flag passed via
// [testcontainers.WithCmdArgs], or with the "remoteWrite_url" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no remote write URL is configured. See
// [WithRemoteWriteURL] for the form of the URL and for the tenant that the
// spans are stored in.
//
// The container exposes the HTTP port 10429. Run waits until "/health"
// returns 200. vtagent checks its flags before it starts serving HTTP, and
// exits if one of them is invalid, so once "/health" answers, vtagent is
// ready to accept spans. If a remote write URL is unreachable, vtagent buffers the
// spans and retries sending them.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command in the order they are passed to Run, so for scalar
// flags the last value wins, while array flags such as "-remoteWrite.url"
// accumulate. [testcontainers.WithCmd] replaces the flags set by the options
// passed before it.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 3+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(
			vmnode.HealthWait(httpPort),
		),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, vmflag.ValidateArgs(vmopt.RequireRemoteWriteURL))

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vtagent: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vtagent HTTP API, as reachable
// from the host, in the form "http://host:port". The package documentation
// lists the useful paths below it.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// OTLPTracesURL returns the URL of the OpenTelemetry (OTLP/HTTP) traces
// ingestion endpoint of vtagent, as reachable from the host, in the form
// "http://host:port/insert/opentelemetry/v1/traces". The endpoint accepts
// protobuf ("Content-Type: application/x-protobuf") and JSON
// ("Content-Type: application/json") request bodies. vtagent forwards the
// spans sent to it to the URLs set with [WithRemoteWriteURL].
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
