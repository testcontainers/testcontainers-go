// Package vmauth provides a Testcontainers module for vmauth, an HTTP
// authentication proxy and load balancer. It can route requests to
// VictoriaMetrics, VictoriaLogs, or VictoriaTraces based on the request path
// and credentials such as a username and password or a bearer token.
package vmauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const (
	// httpPort is the port of the vmauth HTTP server.
	httpPort = "8427/tcp"

	// authConfigPath is the path inside the container where the auth config
	// is copied to.
	authConfigPath = "/etc/vmauth/auth.yml"
)

// Container represents the vmauth container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run starts vmauth on port 8427. vmauth requires an auth config.
// Configure routes with [WithUser], [WithBearerToken]
// and [WithUnauthorizedUser], or supply YAML with [WithAuthConfig] or
// [WithAuthConfigFile]. These options write "/etc/vmauth/auth.yml"
// and require "-auth.config" to point to it.
//
// Run waits for "/health" in server mode and for a successful exit in dry-run
// mode (see [WithDryRun]).
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	settings := options{ConfigSource: vmopt.NewConfigSource("auth config")}
	for _, opt := range opts {
		if o, ok := opt.(Option); ok {
			if err := o(&settings); err != nil {
				return nil, fmt.Errorf("run vmauth: %w", err)
			}
		}
	}

	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 5+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		vmopt.WithDryRunWait(vmnode.HealthWait(httpPort), vmopt.DryRunEnabled),
	)
	hasConfig := settings.IsSet() || settings.hasTypedConfig()
	if hasConfig {
		configFile, err := settings.configFile()
		if err != nil {
			return nil, fmt.Errorf("run vmauth: %w", err)
		}
		moduleOpts = append(moduleOpts,
			testcontainers.WithFiles(configFile),
			testcontainers.WithCmdArgs("-auth.config="+authConfigPath),
		)
	}
	moduleOpts = append(moduleOpts, opts...)
	if hasConfig {
		moduleOpts = append(moduleOpts, vmflag.ValidateArgs(func(req *testcontainers.GenericContainerRequest) error {
			if vmflag.ScalarValue(req, "auth.config") != authConfigPath {
				return errors.New("module configuration requires -auth.config=" + authConfigPath)
			}
			return nil
		}))
	}

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: vmopt.StateContainer{Container: ctr}}
	}

	if err != nil {
		return c, fmt.Errorf("run vmauth: %w", err)
	}

	return c, nil
}

// configFile returns the auth config file to copy into the container, built
// from the raw config options or from the typed ones.
func (o *options) configFile() (testcontainers.ContainerFile, error) {
	f := o.Apply(authConfigPath)

	if o.IsSet() {
		if o.hasTypedConfig() {
			return f, errors.New("WithAuthConfig and WithAuthConfigFile cannot be combined with WithUser, WithBearerToken or WithUnauthorizedUser")
		}

		return f, nil
	}

	data, err := o.config.marshal()
	if err != nil {
		return f, fmt.Errorf("marshal auth config: %w", err)
	}

	f.Reader = bytes.NewReader(data)

	return f, nil
}

// HTTPEndpoint returns the base URL of the vmauth HTTP server, in the form
// "http://host:port". vmauth authenticates the requests sent to it and
// proxies them to the backends of the auth config.
//
// By default vmauth does not proxy the paths of its own built-in endpoints,
// such as "/health", "/metrics" and "/flags": it serves them itself, without
// authentication, so these paths of a backend cannot be reached through
// vmauth. The "-httpInternalListenAddr" flag moves the built-in endpoints to
// another address. vmauth then proxies these paths like any other, including
// the "/health" request that [Run] waits for.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}
