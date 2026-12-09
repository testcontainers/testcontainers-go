// Package vmestimator provides a Testcontainers module for vmestimator, the
// VictoriaMetrics real-time cardinality estimator. vmestimator receives
// series over Prometheus remote write (typically replicated to it by
// vmagent), estimates their cardinality in memory with HyperLogLog sketches,
// and exposes the estimates as Prometheus metrics to be scraped.
package vmestimator

import (
	"context"
	"errors"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const (
	// httpPort is the port of the vmestimator HTTP server.
	httpPort = "8490/tcp"

	// configPath is the path inside the container where the streams config is
	// copied to.
	configPath = "/etc/vmestimator/streams.yaml"
)

// Container represents the vmestimator container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vmestimator container type.
//
// vmestimator requires a streams config or storage nodes. Use [WithConfig]
// or [WithConfigFile] to copy a streams config, or [WithStorageNodes] to
// run in selector mode. The container image or raw options can also supply
// the configuration.
//
// vmestimator caches cardinality estimates for 30 seconds by default.
// Tests that need fresh estimates can set "-cardinalityMetrics.cacheTTL=0"
// with [testcontainers.WithCmdArgs] and poll the metrics page.
//
// The flags for the streams config or the storage nodes come first.
// [WithDeduplicationInterval] and [testcontainers.WithCmdArgs] append their
// flags after them, in the order they are passed to Run, so for scalar flags
// the last value wins, while array flags such as "-storageNode" accumulate.
// [testcontainers.WithCmd] replaces the flags set by the options passed
// before it, including the flags of the module.
//
// The container exposes the HTTP port 8490. Run waits until the "/health"
// endpoint returns 200.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	settings := options{ConfigSource: vmopt.NewConfigSource("config")}
	for _, opt := range opts {
		if o, ok := opt.(Option); ok {
			if err := o(&settings); err != nil {
				return nil, fmt.Errorf("run vmestimator: %w", err)
			}
		}
	}

	moduleOpts := []testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	}
	switch {
	case settings.IsSet() && len(settings.storageNodes) > 0:
		return nil, errors.New("run vmestimator: WithConfig and WithConfigFile cannot be combined with WithStorageNodes")
	case settings.IsSet():
		moduleOpts = append(moduleOpts,
			testcontainers.WithFiles(settings.Apply(configPath)),
			testcontainers.WithCmdArgs("-config="+configPath),
		)
	case len(settings.storageNodes) > 0:
		args := make([]string, 0, len(settings.storageNodes))
		for _, u := range settings.storageNodes {
			args = append(args, "-storageNode="+vmflag.QuoteArrayValue(u))
		}
		moduleOpts = append(moduleOpts, testcontainers.WithCmdArgs(args...))
	}
	moduleOpts = append(moduleOpts, opts...)

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run vmestimator: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vmestimator HTTP API, in the form
// "http://host:port".
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// RemoteWriteURL returns the URL of the Prometheus remote write endpoint of
// vmestimator, in the form "http://host:port/api/v1/write". A container on
// the same Docker network uses the network alias of the vmestimator container
// instead, e.g. "http://vmestimator:8490/api/v1/write".
//
// vmestimator only accepts Prometheus remote write v1 requests compressed
// with snappy or zstd, so the easiest way to send data to it is through
// vmagent. vmestimator counts the same labels in another order as another
// series: start vmagent with the "-sortLabels" flag, unless its clients
// always send the labels of a series in the same order.
func (c *Container) RemoteWriteURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("remote write url: %w", err)
	}

	return endpoint + "/api/v1/write", nil
}

// MetricsURL returns the host URL for /metrics, which serves cardinality
// estimates and operational metrics in Prometheus text format.
func (c *Container) MetricsURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("metrics url: %w", err)
	}

	return endpoint + "/metrics", nil
}
