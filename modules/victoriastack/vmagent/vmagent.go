// Package vmagent provides a Testcontainers module for vmagent, the
// VictoriaMetrics agent. vmagent scrapes Prometheus-compatible targets and
// accepts metrics pushed over Prometheus remote write, the Prometheus text
// exposition format, the InfluxDB line protocol, OpenTelemetry and other
// protocols. It can relabel the metrics, and it forwards them to one or more
// storages that accept Prometheus remote write, such as VictoriaMetrics.
//
// Useful paths relative to [Container.HTTPEndpoint]:
//   - "/api/v1/write": Prometheus remote write ingestion (see
//     [Container.RemoteWriteURL]);
//   - "/api/v1/import/prometheus": ingestion in the Prometheus text
//     exposition format;
//   - "/influx/write": InfluxDB line protocol ingestion;
//   - "/api/v1/targets": the scrape targets and their health;
//   - "/metrics": the vmagent metrics, e.g.
//     "vmagent_remotewrite_requests_total", which counts the requests to each
//     remote write URL by status code ("2XX" for every successful one).
//
// vmagent has no query API, and it answers an ingestion request before it
// forwards the data, which can take a second or more. In tests, read the data
// back from the storage, and poll it until the data arrives.
package vmagent

import (
	"context"
	"fmt"
	"net/http"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// httpPort is the port of the vmagent HTTP server, used both for
	// ingestion and for the introspection API.
	httpPort = "8429/tcp"

	// scrapeConfigPath is the path inside the container where the scrape
	// configuration is copied to.
	scrapeConfigPath = "/etc/vmagent/scrape.yml"
)

// Container represents the vmagent container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vmagent container type.
//
// vmagent requires at least one remote write URL, which can be set with
// [WithRemoteWriteURL], with a "-remoteWrite.url" flag passed via
// [testcontainers.WithCmdArgs], or with the "remoteWrite_url" environment
// variable when the "-envflag.enable" flag is set. Run returns an error,
// before creating the container, if no remote write URL is configured, unless
// a dry run is enabled. See [WithRemoteWriteURL] for the form of the URL.
//
// The container exposes the HTTP port 8429. Run waits until "/ready" returns
// 200, which it does once vmagent has finished the first service discovery of
// its scrape configuration, if it has one. In dry-run mode, Run waits for
// the configuration check to exit. The final "-dryRun" flag selects the mode.
// If the flag is absent, "-envflag.enable" lets vmagent read it from the
// environment. For normal startup, vmagent can buffer data and retry while
// a remote write URL is unreachable.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command in the order they are passed to Run, so for scalar
// flags the last value wins, while array flags such as "-remoteWrite.url" and
// "-remoteWrite.label" accumulate. [testcontainers.WithCmd] replaces the
// flags set by the options passed before it.
// The scrape-config check (-promscrape.config.dryRun) also selects the exit wait.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	readyWait := wait.ForHTTP("/ready").
		WithPort(httpPort).
		WithStatusCodeMatcher(func(status int) bool {
			return status == http.StatusOK
		})

	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 3+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		vmopt.WithDryRunWait(vmopt.LastLogLineWait{Strategy: readyWait}, vmopt.ScrapeDryRunEnabled),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, vmflag.ValidateArgs(requireRemoteWriteURL))

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: vmopt.StateContainer{Container: ctr}}
	}

	if err != nil {
		return c, fmt.Errorf("run vmagent: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vmagent HTTP API, as reachable
// from the host, in the form "http://host:port". The package documentation
// lists the useful paths below it.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// RemoteWriteURL returns the URL of the Prometheus remote write endpoint of
// vmagent, as reachable from the host, in the form
// "http://host:port/api/v1/write". vmagent forwards the data sent to it to
// the URLs set with [WithRemoteWriteURL].
func (c *Container) RemoteWriteURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("remote write url: %w", err)
	}

	return endpoint + "/api/v1/write", nil
}
