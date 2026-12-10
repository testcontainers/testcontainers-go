package vmtest_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

// node has the URL methods of a container, with fixed results.
type node struct {
	endpoint string
	err      error
}

func (n node) HTTPEndpoint(context.Context) (string, error) {
	return n.endpoint, n.err
}

func (n node) SelectURL(_ context.Context, tenant string) (string, error) {
	return n.endpoint + "/select/" + tenant + "/prometheus", n.err
}

func TestURL(t *testing.T) {
	require.Equal(t, "http://localhost:8428", vmtest.URL(t, node{endpoint: "http://localhost:8428"}.HTTPEndpoint))

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.URL(ft, node{err: errors.New("port not found")}.HTTPEndpoint)
	})
	require.Contains(t, msg, "port not found")
}

func TestTenantURL(t *testing.T) {
	selectURL := vmtest.TenantURL(t, node{endpoint: "http://localhost:8481"}.SelectURL, "1:2")
	require.Equal(t, "http://localhost:8481/select/1:2/prometheus", selectURL)

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.TenantURL(ft, node{err: errors.New("port not found")}.SelectURL, "0")
	})
	require.Contains(t, msg, "port not found")
}

func TestHostServer(t *testing.T) {
	var port int

	t.Run("serving", func(t *testing.T) {
		var url string
		port, url = vmtest.HostServer(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "hello from "+r.URL.Path)
		})

		// A container reaches the server by the host name that
		// testcontainers.WithHostPortAccess sets up.
		require.Equal(t, "http://host.testcontainers.internal:"+strconv.Itoa(port), url)

		// On the host, the server listens on the returned port.
		require.Equal(t, "hello from /hook", vmtest.Get(t, "http://127.0.0.1:"+strconv.Itoa(port)+"/hook"))
	})

	// The server is closed with the test that started it.
	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.Get(ft, "http://127.0.0.1:"+strconv.Itoa(port)+"/hook")
	})
	require.Contains(t, msg, "127.0.0.1:"+strconv.Itoa(port))
}
