package vmtest

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
)

// NewNetwork creates a Docker network and removes it when the test ends.
func NewNetwork(tb testing.TB) *testcontainers.DockerNetwork {
	tb.Helper()

	nw, err := network.New(context.Background())
	testcontainers.CleanupNetwork(tb, nw)
	require.NoError(tb, err)

	return nw
}

// URL returns the URL that a method of a container or of a cluster returns,
// such as HTTPEndpoint, SelectEndpoint or JSONLineURL, and fails the test if
// the method returns an error:
//
//	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
func URL(t TestingT, method func(ctx context.Context) (string, error)) string {
	t.Helper()

	result, err := method(context.Background())
	require.NoError(t, err)

	return result
}

// TenantURL is [URL] for the methods that take a tenant, such as InsertURL
// and SelectURL of the VictoriaMetrics cluster packages:
//
//	selectURL := vmtest.TenantURL(t, cluster.SelectURL, "1:2")
func TenantURL(t TestingT, method func(ctx context.Context, tenant string) (string, error), tenant string) string {
	t.Helper()

	result, err := method(context.Background(), tenant)
	require.NoError(t, err)

	return result
}

// PortEndpoint returns the "http://host:port" address at which the test
// reaches the given port of ctr, e.g. the port "8482/tcp" of a cluster node.
func PortEndpoint(t TestingT, ctr testcontainers.Container, port string) string {
	t.Helper()

	endpoint, err := ctr.PortEndpoint(context.Background(), port, "http")
	require.NoError(t, err)

	return endpoint
}

// ReadFile returns the content of the file at path inside ctr.
func ReadFile(t TestingT, ctr testcontainers.Container, path string) string {
	t.Helper()

	rc, err := ctr.CopyFileFromContainer(context.Background(), path)
	require.NoError(t, err)
	defer rc.Close()

	content, err := io.ReadAll(rc)
	require.NoError(t, err)

	return string(content)
}

// Logs returns the logs of ctr.
func Logs(t TestingT, ctr testcontainers.Container) string {
	t.Helper()

	rc, err := ctr.Logs(context.Background())
	require.NoError(t, err)
	defer rc.Close()

	logs, err := io.ReadAll(rc)
	require.NoError(t, err)

	return string(logs)
}

// HostServer starts an HTTP server on the host and closes it when the test
// ends. It returns the port of the server and the URL at which a container
// reaches it. The container must be started with
// testcontainers.WithHostPortAccess(port).
func HostServer(tb testing.TB, handler http.HandlerFunc) (port int, url string) {
	tb.Helper()

	srv := httptest.NewServer(handler)
	tb.Cleanup(srv.Close)

	_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	require.NoError(tb, err)

	port, err = strconv.Atoi(portStr)
	require.NoError(tb, err)

	return port, "http://" + net.JoinHostPort(testcontainers.HostInternal, portStr)
}
