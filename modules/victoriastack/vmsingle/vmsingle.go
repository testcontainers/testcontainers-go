// Package vmsingle provides a Testcontainers module for single-node
// VictoriaMetrics, a time series database that is compatible with the
// Prometheus querying API. It accepts data over many protocols on its HTTP
// port: Prometheus remote write, the Prometheus text exposition format, the
// InfluxDB line protocol, OpenTelemetry and others.
package vmsingle

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const (
	// httpPort is the port of the VictoriaMetrics HTTP server, used both for
	// ingestion and querying.
	httpPort = "8428/tcp"

	// scrapeConfigPath is the path inside the container where the scrape
	// configuration is copied to.
	scrapeConfigPath = "/etc/victoriametrics/scrape.yml"
)

// Container represents the single-node VictoriaMetrics container type used in
// the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the single-node VictoriaMetrics container type.
//
// The container exposes HTTP port 8428. By default, Run waits for "/health"
// to return 200. In dry-run mode, Run waits for the configuration check to
// exit. The final "-dryRun" flag selects the mode. If the flag is absent,
// "-envflag.enable" lets VictoriaMetrics read it from the environment.
// The scrape-config check (-promscrape.config.dryRun) also selects the exit wait.
//
// Module options and [testcontainers.WithCmdArgs] append their flags in the
// order they are passed. For scalar flags the last value wins.
// [testcontainers.WithCmd] replaces the flags set by earlier options.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 2+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		vmopt.WithDryRunWait(vmnode.HealthWait(httpPort), vmopt.ScrapeDryRunEnabled),
	)
	moduleOpts = append(moduleOpts, opts...)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: vmopt.StateContainer{Container: ctr}}
	}

	if err != nil {
		return c, fmt.Errorf("run vmsingle: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the VictoriaMetrics HTTP API as
// reachable from the host, in the form "http://host:port". It serves both
// ingestion (e.g. "/api/v1/import/prometheus") and the Prometheus querying
// API (e.g. "/api/v1/query"). Containers on the same Docker network reach
// VictoriaMetrics at "http://<alias>:8428" instead, with the network alias of
// this container.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// RemoteWriteURL returns the URL of the Prometheus remote write endpoint as
// reachable from the host, in the form "http://host:port/api/v1/write". A
// vmagent container on the same Docker network writes to
// "http://<alias>:8428/api/v1/write" instead.
func (c *Container) RemoteWriteURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("remote write url: %w", err)
	}

	return endpoint + "/api/v1/write", nil
}

// ForceFlush makes the samples ingested before the call available for
// querying, by sending a POST request to the "/internal/force_flush" endpoint.
// Without a flush, new samples can take a few seconds to become searchable.
// One call is enough for samples ingested directly by the single node.
//
// A query can still miss a flushed sample, for two reasons. First,
// "/api/v1/query" and "/api/v1/query_range" hide the samples newer than 30
// seconds (the "-search.latencyOffset" flag): pass the "latency_offset=1ms"
// query argument, use [WithLatencyOffset], or read the data with
// "/api/v1/export". Second, a query without a "time" argument and an export
// without "end" use the current time rounded down to the whole second, so
// they miss a sample timestamped later in that second: timestamp the samples
// of a test a few seconds in the past, or retry.
func (c *Container) ForceFlush(ctx context.Context) error {
	if err := vmnode.ForceFlush(ctx, c.Container, httpPort); err != nil {
		return fmt.Errorf("force flush: %w", err)
	}

	return nil
}
