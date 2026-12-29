package iggy_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/iggy"
)

const testImage = "apache/iggy:0.10.0"

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name               string
		opts               []testcontainers.ContainerCustomizer
		username, password string
	}{
		{name: "defaults", username: "iggy", password: "iggy"},
		{
			name:     "credentials",
			opts:     []testcontainers.ContainerCustomizer{iggy.WithCredentials("admin", "s3cret-password")},
			username: "admin", password: "s3cret-password",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			ctr, err := iggy.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)
			require.Equal(t, tt.username, ctr.Username())
			require.Equal(t, tt.password, ctr.Password())

			connectionString, err := ctr.ConnectionString(ctx)
			require.NoError(t, err)
			endpoint, err := ctr.PortEndpoint(ctx, "8090/tcp", "")
			require.NoError(t, err)
			require.Equal(t, "iggy://"+tt.username+":"+tt.password+"@"+endpoint, connectionString)

			httpEndpoint, err := ctr.HTTPEndpoint(ctx)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, login(t, httpEndpoint, tt.username, tt.password))
			require.NotEqual(t, http.StatusOK, login(t, httpEndpoint, tt.username, "wrong-password"))
		})
	}
}

func login(t *testing.T, endpoint, username, password string) int {
	t.Helper()
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint+"/users/login", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	return resp.StatusCode
}

// TestInvalidCredentials verifies invalid settings fail before a container is created.
func TestInvalidCredentials(t *testing.T) {
	for _, tt := range []struct {
		name string
		opt  testcontainers.ContainerCustomizer
		want string
	}{
		{"short username", iggy.WithCredentials("ab", "password"), "username must be between 3 and 50 bytes"},
		{"long username", iggy.WithCredentials(strings.Repeat("a", 51), "password"), "username must be between 3 and 50 bytes"},
		{"short password", iggy.WithCredentials("admin", "ab"), "password must be between 3 and 100 bytes"},
		{"long password", iggy.WithCredentials("admin", strings.Repeat("a", 101)), "password must be between 3 and 100 bytes"},
		{"delimiter", iggy.WithCredentials("admin", "p@ssword"), "must not contain"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := iggy.Run(t.Context(), testImage, tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, tt.want)
			require.Nil(t, ctr)
		})
	}
}
