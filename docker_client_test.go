package testcontainers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/internal/config"
	"github.com/testcontainers/testcontainers-go/internal/core"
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

func TestNewDockerClientWithOpts_socketDiscoveryError(t *testing.T) {
	// The daemon answers the host check and the Info call of the constructor,
	// but fails the Info call of the Docker socket discovery with an HTTP 500.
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
	t.Setenv("TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE", "")
	require.NoError(t, os.Unsetenv("TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE"))

	reset := func() {
		config.Reset()
		core.ResetDiscoveryCache()
		dockerInfoLock.Lock()
		dockerInfo, dockerInfoSet = client.SystemInfoResult{}, false
		dockerInfoLock.Unlock()
	}
	reset()
	t.Cleanup(reset)

	cli, err := NewDockerClientWithOpts(context.Background())
	require.Error(t, err)
	require.ErrorIs(t, err, errDockerSocketDiscovery)
	require.Nil(t, cli)
}
