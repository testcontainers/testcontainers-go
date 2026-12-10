// Package vlagent provides a Testcontainers module for vlagent, the
// VictoriaLogs agent. vlagent accepts logs over the same ingestion APIs as
// VictoriaLogs (JSON lines, Elasticsearch bulk API, Loki, OpenTelemetry,
// Datadog, Splunk, journald, syslog, etc.) and forwards them to one or more
// VictoriaLogs instances, single-node or cluster.
//
// Useful paths relative to [Container.HTTPEndpoint]:
//   - "/insert/jsonline": JSON lines ingestion (see [Container.JSONLineURL]);
//   - "/insert/elasticsearch/_bulk": Elasticsearch bulk API ingestion;
//   - "/insert/loki/api/v1/push": Loki push API ingestion;
//   - "/insert/opentelemetry/v1/logs": OpenTelemetry logs ingestion (protobuf);
//   - "/insert/native" and "/insert/multitenant/native": the VictoriaLogs
//     native protocol, to chain vlagents (see [WithRemoteWriteURL]);
//   - "/metrics": the vlagent metrics, e.g.
//     "vlagent_remotewrite_requests_total", which counts the requests to each
//     remote write URL by status code ("2XX" for every successful one).
//
// vlagent has no query API, and it answers an ingestion request before it
// forwards the logs, which can take a second or more. In tests, read the logs
// back from VictoriaLogs, and poll it until the logs arrive.
package vlagent

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// httpPort is the port of the vlagent HTTP server, used both for ingestion
// and for the introspection API.
const httpPort = "9429/tcp"

// Container represents the vlagent container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vlagent container type.
//
// vlagent requires at least one remote write URL, which can be set with
// [WithRemoteWriteURL], with a "-remoteWrite.url" flag passed via
// [testcontainers.WithCmdArgs], or with the "remoteWrite_url" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no remote write URL is configured. See
// [WithRemoteWriteURL] for the form of the URL and for the tenant that the
// logs are stored in.
//
// The container exposes the HTTP port 9429. Run waits until "/health" returns
// 200. vlagent checks its flags before it starts serving HTTP, and exits if
// one of them is invalid, so once "/health" answers, vlagent is ready to
// accept logs. If a remote write URL is unreachable, vlagent buffers the
// logs and retries sending them.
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
		return c, fmt.Errorf("run vlagent: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vlagent HTTP API, as reachable
// from the host, in the form "http://host:port". The package documentation
// lists the useful paths below it.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// JSONLineURL returns the URL of the JSON lines ingestion endpoint of
// vlagent, as reachable from the host, in the form
// "http://host:port/insert/jsonline". The request body holds one JSON object
// per line; the "_msg_field", "_time_field" and "_stream_fields" query
// arguments name the message, timestamp and log stream fields. vlagent
// forwards the logs sent to it to the URLs set with [WithRemoteWriteURL].
//
// Do not send the body with the "application/x-www-form-urlencoded" or
// "multipart/form-data" content type, which some HTTP clients use by default:
// vlagent then parses the body as a form and forwards nothing, while still
// responding with 200. Use e.g. "application/stream+json".
func (c *Container) JSONLineURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("json line url: %w", err)
	}

	return endpoint + "/insert/jsonline", nil
}
