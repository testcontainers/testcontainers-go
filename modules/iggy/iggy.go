// Package iggy provides a Testcontainers module for Apache Iggy, a persistent message streaming platform.
package iggy

import (
	"context"
	"fmt"
	"strings"

	"github.com/docker/go-units"
	"github.com/moby/moby/api/types/container"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	tcpPort  = "8090/tcp"
	httpPort = "3000/tcp"

	usernameEnv = "IGGY_ROOT_USERNAME"
	passwordEnv = "IGGY_ROOT_PASSWORD"

	defaultUsername = "iggy"
	defaultPassword = "iggy"
)

// Container represents a single-node Apache Iggy container.
type Container struct {
	testcontainers.Container
	username string
	password string
}

// Run starts a single-node Apache Iggy server, and waits until its TCP port
// is open and its HTTP API answers.
//
// The container runs without the default seccomp profile of Docker, which blocks
// the io_uring system calls that Iggy requires.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 5+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(tcpPort, httpPort),
		testcontainers.WithEnv(map[string]string{
			usernameEnv: defaultUsername,
			passwordEnv: defaultPassword,
			// Iggy listens on the loopback interface by default.
			"IGGY_TCP_ADDRESS":  "0.0.0.0:8090",
			"IGGY_HTTP_ADDRESS": "0.0.0.0:3000",
			// Iggy does not start on a wildcard address without an advertised one.
			// Clients of a single node keep using the address they connected to.
			"IGGY_NODE_ADVERTISED_ADDRESS": "127.0.0.1",
		}),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.SecurityOpt = append(hc.SecurityOpt, "seccomp=unconfined")
			// Iggy locks memory for io_uring and does not start with a low limit.
			hc.Ulimits = append(hc.Ulimits, &units.Ulimit{Name: "memlock", Soft: -1, Hard: -1})
		}),
		testcontainers.WithWaitStrategy(
			wait.ForListeningPort(tcpPort),
			wait.ForHTTP("/ping").WithPort(httpPort),
		),
	)
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, testcontainers.CustomizeRequestOption(validateCredentials))

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr, username: defaultUsername, password: defaultPassword}
	}
	if err != nil {
		return c, fmt.Errorf("run iggy: %w", err)
	}

	inspect, err := ctr.Inspect(ctx)
	if err != nil {
		return c, fmt.Errorf("inspect iggy: %w", err)
	}
	var foundUsername, foundPassword bool
	for _, env := range inspect.Config.Env {
		if v, ok := strings.CutPrefix(env, usernameEnv+"="); ok {
			c.username, foundUsername = v, true
		}
		if v, ok := strings.CutPrefix(env, passwordEnv+"="); ok {
			c.password, foundPassword = v, true
		}
		if foundUsername && foundPassword {
			break
		}
	}

	return c, nil
}

// Username returns the name of the root user.
func (c *Container) Username() string { return c.username }

// Password returns the password of the root user.
func (c *Container) Password() string { return c.password }

// ConnectionString returns the connection string of the TCP endpoint for the
// Iggy SDKs, with the credentials of the root user, for example
// "iggy://iggy:iggy@localhost:49153".
func (c *Container) ConnectionString(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, tcpPort, "")
	if err != nil {
		return "", fmt.Errorf("port endpoint: %w", err)
	}
	return fmt.Sprintf("iggy://%s:%s@%s", c.username, c.password, endpoint), nil
}

// HTTPEndpoint returns the URL of the HTTP API, for example "http://localhost:49154".
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("port endpoint: %w", err)
	}
	return endpoint, nil
}
