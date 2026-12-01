package ministack

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	defaultPort         = 4566
	ministackHostEnvVar = "MINISTACK_HOST"
)

// Run creates an instance of the ministack container type
// - overrideReq: a function that can be used to override the default container request, usually used to set the image version, environment variables for ministack, etc.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	dockerHost := testcontainers.MustExtractDockerSocket(ctx)

	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 5+len(opts)+1)
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(fmt.Sprintf("%d/tcp", defaultPort)),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/_ministack/health").WithPort("4566/tcp").WithStartupTimeout(120*time.Second)),
		testcontainers.WithEnv(map[string]string{}),
		testcontainers.WithHostConfigModifier(func(hostConfig *container.HostConfig) {
			hostConfig.Binds = []string{dockerHost + ":/var/run/docker.sock"}
		}),
		testcontainers.WithLogger(log.Default()),
	)

	moduleOpts = append(moduleOpts, opts...)

	// configure the docker host after all the options have been applied
	moduleOpts = append(moduleOpts, configureDockerHost(ministackHostEnvVar))

	var c *Container
	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	if ctr != nil {
		c = &Container{Container: ctr}
	}
	if err != nil {
		return c, fmt.Errorf("run ministack: %w", err)
	}

	return c, nil
}

// ResetState wipes state. If init is true, boot init scripts are re-run synchronously
// and ready.d scripts are re-run in the background. In that case, ResetState waits for
// /_ministack/ready to return 200 before returning. If init is false, no init scripts
// are re-run and ResetState does not wait for ready.d scripts that may already be running.
func (m *Container) ResetState(ctx context.Context, init bool) error {
	pe, err := m.PortEndpoint(ctx, "4566/tcp", "http")
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pe+`/_ministack/reset`, nil)
	if err != nil {
		return err
	}
	if init {
		q := req.URL.Query()
		q.Set("init", "1")
		req.URL.RawQuery = q.Encode()
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf(`expected status 200 OK, got %s`, resp.Status)
	}

	if init {
		ready := wait.ForHTTP("/_ministack/ready").WithPort("4566/tcp").WithStartupTimeout(120 * time.Second)
		if err := ready.WaitUntilReady(ctx, m); err != nil {
			return fmt.Errorf("wait for ministack ready scripts: %w", err)
		}
	}

	return nil
}

// configureDockerHost returns an option that configures the docker host environment variable
func configureDockerHost(envVar string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		reason, err := setDockerHost(req, envVar)
		if err != nil {
			return err
		}
		if value, ok := req.Env[envVar]; ok {
			req.Logger.Printf("Setting %s to %s (%s)\n", envVar, value, reason)
		} else {
			req.Logger.Printf("Leaving %s unset (%s)\n", envVar, reason)
		}
		return nil
	}
}

func setDockerHost(req *testcontainers.GenericContainerRequest, envVar string) (string, error) {
	if _, ok := req.Env[envVar]; ok {
		return "explicitly as environment variable", nil
	}

	// if the container is not connected to the default network, use the last network alias in the first network
	// for that we need to check if the container is connected to a network and if it has network aliases
	if len(req.Networks) > 0 && len(req.NetworkAliases) > 0 && len(req.NetworkAliases[req.Networks[0]]) > 0 {
		alias := req.NetworkAliases[req.Networks[0]][len(req.NetworkAliases[req.Networks[0]])-1]

		req.Env[envVar] = alias
		return "to match last network alias on container with non-default network", nil
	}

	return "host-side clients use the mapped port through Host header reflection", nil
}
