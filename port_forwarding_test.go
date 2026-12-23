package testcontainers_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/internal/core"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	expectedResponse = "Hello, World!"
)

func TestExposeHostPorts(t *testing.T) {
	const numberOfPorts = 3

	hostPorts := make([]int, numberOfPorts)

	for i := range hostPorts {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, expectedResponse)
		}))

		hostPorts[i] = server.Listener.Addr().(*net.TCPAddr).Port

		t.Cleanup(server.Close)
	}

	singlePort := hostPorts[0:1]

	t.Run("single-port", func(t *testing.T) {
		testExposeHostPorts(t, singlePort, false, false)
	})

	t.Run("single-port-network", func(t *testing.T) {
		testExposeHostPorts(t, singlePort, true, false)
	})

	t.Run("single-port-host-access", func(t *testing.T) {
		testExposeHostPorts(t, singlePort, false, true)
	})

	t.Run("single-port-network-host-access", func(t *testing.T) {
		testExposeHostPorts(t, singlePort, true, true)
	})

	t.Run("multi-port", func(t *testing.T) {
		testExposeHostPorts(t, hostPorts, false, false)
	})

	t.Run("multi-port-network", func(t *testing.T) {
		testExposeHostPorts(t, hostPorts, true, false)
	})

	t.Run("multi-port-host-access", func(t *testing.T) {
		testExposeHostPorts(t, hostPorts, false, true)
	})

	t.Run("multi-port-network-host-access", func(t *testing.T) {
		testExposeHostPorts(t, hostPorts, true, true)
	})
}

func TestExposeHostPorts_HostStartsAfterCreation(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, expectedResponse)
	}))
	t.Cleanup(server.Close)

	addr := server.Listener.Addr().String()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	// NewUnstartedServer already listens; close it so tunnel setup has no host listener.
	require.NoError(t, server.Listener.Close())

	testExposeHostPorts(t, []int{port}, false, true,
		testcontainers.WithLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PostCreates: []testcontainers.ContainerHook{
				func(ctx context.Context, _ testcontainers.Container) error {
					var config net.ListenConfig
					listener, err := config.Listen(ctx, "tcp", addr)
					if err != nil {
						return err
					}
					server.Listener = listener
					server.Start()
					return nil
				},
			},
		}),
	)
}

func TestExposeHostPorts_CreateFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	errPreCreate := errors.New("pre-create failed")
	var sshdIDs []string

	c, err := testcontainers.Run(ctx, "alpine",
		testcontainers.WithHostPortAccess(8080),
		testcontainers.WithLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PreCreates: []testcontainers.ContainerRequestHook{
				func(ctx context.Context, _ testcontainers.ContainerRequest) error {
					// The SSHD container is already running at this point.
					containers, err := cli.ContainerList(ctx, client.ContainerListOptions{
						Filters: make(client.Filters).Add("label", core.LabelSessionID+"="+testcontainers.SessionID()),
					})
					if err != nil {
						return err
					}
					for _, ctr := range containers.Items {
						if strings.Contains(ctr.Image, "testcontainers/sshd") {
							sshdIDs = append(sshdIDs, ctr.ID)
						}
					}
					return errPreCreate
				},
			},
		}),
	)
	testcontainers.CleanupContainer(t, c)
	require.ErrorIs(t, err, errPreCreate)
	require.Len(t, sshdIDs, 1)

	_, err = cli.ContainerInspect(ctx, sshdIDs[0], client.ContainerInspectOptions{})
	require.ErrorIs(t, err, errdefs.ErrNotFound, "the sshd container should have been removed")
}

func testExposeHostPorts(t *testing.T, hostPorts []int, hasNetwork, hasHostAccess bool, extraOpts ...testcontainers.ContainerCustomizer) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second*10)
	defer cancel()

	var hostAccessPorts []int
	if hasHostAccess {
		hostAccessPorts = hostPorts
	}

	// hostAccessPorts {
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithHostPortAccess(hostAccessPorts...),
		testcontainers.WithCmd("top"),
	}
	// }

	if hasHostAccess {
		waitStrategies := make([]wait.Strategy, len(hostPorts))
		for i, port := range hostPorts {
			waitStrategies[i] = wait.
				ForExec([]string{"wget", "-q", "-O", "-", "-T", "2", fmt.Sprintf("http://%s:%d", testcontainers.HostInternal, port)}).
				WithResponseMatcher(func(body io.Reader) bool {
					bs, err := io.ReadAll(body)
					return err == nil && string(bs) == expectedResponse
				})
		}
		opts = append(opts, testcontainers.WithWaitStrategy(waitStrategies...))
	}

	if hasNetwork {
		nw, err := network.New(ctx)
		require.NoError(t, err)
		testcontainers.CleanupNetwork(t, nw)

		opts = append(opts, network.WithNetwork([]string{"myalpine"}, nw))

	}

	opts = append(opts, extraOpts...)
	c, err := testcontainers.Run(ctx, "alpine", opts...)
	testcontainers.CleanupContainer(t, c)
	require.NoError(t, err)

	if hasHostAccess {
		// Verify that the container can access the host ports.
		containerHasHostAccess(t, c, hostPorts...)
		return
	}

	// Verify that the container cannot access the host ports.
	containerHasNoHostAccess(t, c, hostPorts...)
}

// httpRequest sends an HTTP request from the container to the host port via
// [testcontainers.HostInternal] address.
func httpRequest(t *testing.T, c testcontainers.Container, port int) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	// wgetHostInternal {
	code, reader, err := c.Exec(
		ctx,
		[]string{"wget", "-q", "-O", "-", "-T", "2", fmt.Sprintf("http://%s:%d", testcontainers.HostInternal, port)},
		tcexec.Multiplexed(),
	)
	// }
	require.NoError(t, err)

	// read the response
	bs, err := io.ReadAll(reader)
	require.NoError(t, err)

	return code, string(bs)
}

// containerHasHostAccess verifies that the container can access the host ports
// via [testcontainers.HostInternal] address.
func containerHasHostAccess(t *testing.T, c testcontainers.Container, ports ...int) {
	t.Helper()
	for _, port := range ports {
		code, response := httpRequest(t, c, port)
		require.Zero(t, code)
		require.Equal(t, expectedResponse, response)
	}
}

// containerHasNoHostAccess verifies that the container cannot access the host ports
// via [testcontainers.HostInternal] address.
func containerHasNoHostAccess(t *testing.T, c testcontainers.Container, ports ...int) {
	t.Helper()
	for _, port := range ports {
		code, response := httpRequest(t, c, port)
		require.NotZero(t, code)
		require.Contains(t, response, "bad address")
	}
}
