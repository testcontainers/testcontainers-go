package vmauth_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmauth"
)

func TestWithDryRun(t *testing.T) {
	ctx := context.Background()

	t.Run("disabled-by-later-flag", func(t *testing.T) {
		ctr, err := vmauth.Run(ctx, testImage,
			vmauth.WithAuthConfig(strings.NewReader("{}")),
			vmauth.WithDryRun(),
			testcontainers.WithCmdArgs("-dryRun=false"),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)

		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.True(t, state.Running)
	})

	t.Run("valid-config", func(t *testing.T) {
		ctr, err := vmauth.Run(ctx, testImage,
			vmauth.WithUser("user", "pass", backendURL),
			vmauth.WithDryRun(),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)

		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Equal(t, 0, state.ExitCode)
	})

	t.Run("invalid-config", func(t *testing.T) {
		ctr, err := vmauth.Run(ctx, testImage,
			vmauth.WithAuthConfig(strings.NewReader("users:\n  - unknown_field: 1\n")),
			vmauth.WithDryRun(),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.ErrorContains(t, err, "run vmauth")
		require.ErrorContains(t, err, "dry run: configuration check failed with exit code")
		require.ErrorContains(t, err, "unknown_field")
		require.NotNil(t, ctr)
	})
}

func TestWithResponseTimeout(t *testing.T) {
	ctx := context.Background()

	// The backend answers after the response timeout of vmauth.
	port, slowURL := vmtest.HostServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
			_, _ = io.WriteString(w, "late")
		case <-r.Context().Done():
		}
	})

	ctr, err := vmauth.Run(ctx, testImage,
		testcontainers.WithHostPortAccess(port),
		vmauth.WithUnauthorizedUser(slowURL),
		vmauth.WithResponseTimeout(500*time.Millisecond),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "500ms", vmtest.Flags(t, endpoint)["-responseTimeout"])

	start := time.Now()
	status, body := vmtest.Do(t, http.MethodGet, endpoint+"/slow")
	require.Less(t, time.Since(start), 4*time.Second, "vmauth waited for the backend")
	require.Equal(t, http.StatusBadGateway, status, body)
	require.NotContains(t, body, "late")
}

func TestWithRetryStatusCodes(t *testing.T) {
	ctx := context.Background()

	// The first backend always answers 503, the second one answers 200.
	var unavailableRequests atomic.Int32
	unavailablePort, unavailableURL := vmtest.HostServer(t, func(w http.ResponseWriter, _ *http.Request) {
		unavailableRequests.Add(1)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	okPort, okURL := vmtest.HostServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})

	// With the "first_available" policy vmauth sends every request to the
	// first backend, as long as it considers it available.
	authConfig := fmt.Sprintf(`unauthorized_user:
  url_prefix:
    - %s
    - %s
  load_balancing_policy: first_available
`, unavailableURL, okURL)

	ctr, err := vmauth.Run(ctx, testImage,
		testcontainers.WithHostPortAccess(unavailablePort, okPort),
		vmauth.WithAuthConfig(strings.NewReader(authConfig)),
		vmauth.WithRetryStatusCodes(http.StatusBadGateway, http.StatusServiceUnavailable),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "502,503", vmtest.Flags(t, endpoint)["-retryStatusCodes"])

	// The first backend answered 503, and vmauth retried the request on the
	// second one instead of returning that response.
	require.Equal(t, "ok", vmtest.Get(t, endpoint+"/data"))
	require.Equal(t, int32(1), unavailableRequests.Load())
}

func TestWithRetryStatusCodes_replacesPrevious(t *testing.T) {
	cmd := probeCmd(t,
		vmauth.WithRetryStatusCodes(http.StatusInternalServerError),
		vmauth.WithRetryStatusCodes(http.StatusBadGateway, http.StatusServiceUnavailable),
	)
	require.Equal(t, []string{"-retryStatusCodes=502,503"}, cmd)
}

func TestRun_invalidFlagOptions(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		opt     testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "zero-response-timeout", opt: vmauth.WithResponseTimeout(0), wantErr: "response timeout must be positive, got 0s"},
		{name: "negative-response-timeout", opt: vmauth.WithResponseTimeout(-time.Second), wantErr: "response timeout must be positive, got -1s"},
		{name: "no-retry-status-codes", opt: vmauth.WithRetryStatusCodes(), wantErr: "at least one retry status code is required"},
		{name: "too-small-retry-status-code", opt: vmauth.WithRetryStatusCodes(503, 99), wantErr: "retry status code must be between 100 and 599, got 99"},
		{name: "too-big-retry-status-code", opt: vmauth.WithRetryStatusCodes(600), wantErr: "retry status code must be between 100 and 599, got 600"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmauth.Run(ctx, testImage, tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, tt.wantErr)
			require.ErrorContains(t, err, "run vmauth")
			require.Nil(t, ctr)
		})
	}
}
