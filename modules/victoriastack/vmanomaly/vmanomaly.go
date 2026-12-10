// Package vmanomaly provides a Testcontainers module for vmanomaly. It reads
// time series from VictoriaMetrics or derives them from VictoriaLogs logs
// and VictoriaTraces spans with LogsQL stats queries. It writes anomaly
// scores and predictions as time series to VictoriaMetrics.
//
// Running the vmanomaly service requires the VictoriaMetrics
// Enterprise Solution Agreement (ESA, https://victoriametrics.com/legal/esa/)
// to be accepted, e.g. with [WithAcceptEULA]. [WithDryRun] validates a
// configuration without starting the service or accepting the ESA.
package vmanomaly

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const (
	// httpPort is the default port of the vmanomaly HTTP server, which serves
	// the UI, the API, the health check and the metrics. The image does not
	// expose it.
	httpPort = "8490/tcp"

	// configPath is the path inside the container where the vmanomaly config
	// is copied to.
	configPath = "/etc/vmanomaly/config.yaml"
)

// Container represents the vmanomaly container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vmanomaly container type.
//
// vmanomaly does not start until the VictoriaMetrics Enterprise Solution
// Agreement (ESA, https://victoriametrics.com/legal/esa/) is accepted. Accept
// it with [WithAcceptEULA]. Run also recognizes the other forms of acceptance
// that vmanomaly documents, passed with [testcontainers.WithCmdArgs] or
// [testcontainers.WithEnv]: another spelling of the "--eula" flag, such as
// "-eula" or "--eula=true"; a non-empty value of the deprecated "--license"
// or "--licenseFile" flag; or a non-empty "VM_LICENSE_FILE" environment
// variable, which is the default value of "--licenseFile". Run returns an
// error before it creates a service container if the ESA is not accepted.
// Use [WithDryRun] to validate the configuration without accepting the ESA.
// Run then waits for the validation process to exit and checks its exit code.
//
// vmanomaly requires a config. Use [WithConfig] or [WithConfigFile] to supply
// it, or pass a config path available inside the image. Start its
// datasource first: vmanomaly checks it at startup. If the datasource is
// unreachable, vmanomaly does not exit: it keeps restarting its scheduler,
// which retries the connection with a backoff.
//
// [WithConfig] and [WithConfigFile] copy the config to
// "/etc/vmanomaly/config.yaml" inside the container.
// The container command starts with this path, which vmanomaly takes as a
// positional argument, and the flags of [WithAcceptEULA] and of
// [testcontainers.WithCmdArgs] follow it in the order the options are passed.
// [testcontainers.WithCmd] replaces the config path and the flags set by the
// options passed before it, so the command that it sets must name a config
// file.
//
// vmanomaly merges all the config files named on its command line. To add
// one, copy it with [testcontainers.WithFiles] and pass its path with
// [testcontainers.WithCmdArgs]. Set the FileMode of the file to 0o644,
// because vmanomaly does not run as root, and pass the path before any flag
// that takes a value, such as "--loggerLevel=WARNING": vmanomaly rejects a
// config path that follows such a flag.
//
// Run exposes the port 8490/tcp and waits until the "/health" endpoint
// returns 200. This only shows that vmanomaly is up: "/health" returns 200
// even when the datasource is unreachable. To check that a model has run,
// query the writer's backend for a series such as "anomaly_score", or check
// vmanomaly's own metrics (see [Container.MetricsURL]).
//
// A config that changes the "server" section needs matching options. For
// "port: 8491", expose the port with [testcontainers.WithExposedPorts],
// replace the probe with [testcontainers.WithWaitStrategy] and
// wait.ForHTTP("/health").WithPort("8491/tcp"), and build the URL of the
// server with ctr.PortEndpoint(ctx, "8491/tcp", "http"):
// [Container.HTTPEndpoint] and [Container.MetricsURL] always point at the
// port 8490. In the same way, a "path_prefix" comes before "/health" in the
// path of the probe, and a server with a TLS certificate needs WithTLS on the
// probe and "https" in the URL.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	settings := options{ConfigSource: vmopt.NewConfigSource("config")}
	for _, opt := range opts {
		if o, ok := opt.(Option); ok {
			if err := o(&settings); err != nil {
				return nil, fmt.Errorf("run vmanomaly: %w", err)
			}
		}
	}

	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 5+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		vmopt.WithDryRunWait(vmnode.HealthWait(httpPort), isDryRun),
	)
	if settings.IsSet() {
		moduleOpts = append(moduleOpts,
			testcontainers.WithFiles(settings.Apply(configPath)),
			testcontainers.WithCmdArgs(configPath),
		)
	}
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, vmflag.ValidateArgs(validateESA))

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: vmopt.StateContainer{Container: ctr}}
	}

	if err != nil {
		return c, fmt.Errorf("run vmanomaly: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vmanomaly HTTP server, in the form
// "http://host:port". The server provides the web UI at "/vmui/", the API
// reference at "/docs", the API (e.g. "/api/v1/server/buildinfo"), and the
// "/health" and "/metrics" endpoints.
//
// The URL points at container port 8490/tcp, the default port of the server:
// see [Run] for a config that changes the server settings.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// MetricsURL returns the URL of the metrics page of vmanomaly, in the form
// "http://host:port/metrics". The page holds the metrics of the schedulers,
// models, reader and writer of the config, e.g. "vmanomaly_model_runs_total"
// and "vmanomaly_writer_datapoints_sent_total", in the Prometheus text
// exposition format.
func (c *Container) MetricsURL(ctx context.Context) (string, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("metrics url: %w", err)
	}

	return endpoint + "/metrics", nil
}
