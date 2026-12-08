package testcontainers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

func TestGetDockerInfo(t *testing.T) {
	t.Run("works", func(t *testing.T) {
		ctx := context.Background()
		c, err := NewDockerClientWithOpts(ctx)
		require.NoError(t, err)

		info, err := c.Info(ctx, client.InfoOptions{})
		require.NoError(t, err)
		require.NotNil(t, info)
	})

	t.Run("is goroutine safe", func(t *testing.T) {
		ctx := context.Background()
		c, err := NewDockerClientWithOpts(ctx)
		require.NoError(t, err)

		count := 1024
		wg := sync.WaitGroup{}
		wg.Add(count)

		for range count {
			go func() {
				defer wg.Done()
				info, err := c.Info(ctx, client.InfoOptions{})
				require.NoError(t, err)
				require.NotNil(t, info)
			}()
		}
		wg.Wait()
	})
}

// The subprocess owns the process-wide Docker discovery and info caches.
func TestNewDockerClientWithOpts_socketDiscoveryError(t *testing.T) {
	if os.Getenv("TCGO_SOCKET_DISCOVERY_TEST") == "" {
		binary, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestNewDockerClientWithOpts_socketDiscoveryError$")
		cmd.Env = append(os.Environ(), "TCGO_SOCKET_DISCOVERY_TEST=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	// /info calls: 1. host check, 2. constructor Info, 3. socket discovery Info, which fails with an HTTP 500.
	var infoCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/info") {
			w.WriteHeader(http.StatusOK)
			return
		}
		if infoCalls.Add(1) > 2 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)

	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir()) // Windows support
	t.Setenv("DOCKER_HOST", "tcp://"+srv.Listener.Addr().String())
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("TESTCONTAINERS_PROVIDER", "")
	t.Setenv("TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE", "")
	require.NoError(t, os.Unsetenv("TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE"))

	cli, err := NewDockerClientWithOpts(context.Background())
	require.ErrorIs(t, err, errDockerSocketDiscovery)
	require.Nil(t, cli)
}
