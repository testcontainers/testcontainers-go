package vmauth_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmauth"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage     = "victoriametrics/vmauth:v1.158.0"
	vmsingleImage = "victoriametrics/victoria-metrics:v1.158.0"

	// backendURL is the URL of the vmsingle backend inside the network.
	backendURL = "http://vmsingle:8428"

	// authConfigPath is where the module copies the auth config.
	authConfigPath = "/etc/vmauth/auth.yml"

	// missingAuthBody is in the response of vmauth to a request without
	// credentials that no unauthorized user routes: with no unauthorized user
	// at all, or with one whose "url_map" does not match the path.
	missingAuthBody = "missing 'Authorization' request header"
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmauth.Run(ctx, testImage, vmauth.WithAuthConfig(strings.NewReader("{}")))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)

	// vmauth serves its built-in endpoints itself, without authentication.
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))
	require.Equal(t, map[string]string{"-auth.config": authConfigPath}, vmtest.Flags(t, endpoint))

	// The supplied auth config is empty: every proxied request is rejected.
	require.JSONEq(t, `{}`, vmtest.ReadFile(t, ctr, authConfigPath))

	status, body := vmtest.Do(t, http.MethodGet, endpoint+"/api/v1/query?query=up")
	require.Equal(t, http.StatusUnauthorized, status)
	require.Contains(t, body, missingAuthBody)
}

// Without a config option, only caller-supplied flags reach the command.
func TestRun_flagOrder(t *testing.T) {
	cmd := probeCmd(t,
		testcontainers.WithCmdArgs("-responseTimeout=5s"),
		vmauth.WithResponseTimeout(10*time.Second),
		vmauth.WithRetryStatusCodes(http.StatusBadGateway, http.StatusServiceUnavailable),
		testcontainers.WithCmdArgs("-maxConcurrentRequests=10"),
		vmauth.WithDryRun(),
	)
	require.Equal(t, []string{
		"-responseTimeout=5s",
		"-responseTimeout=10s",
		"-retryStatusCodes=502,503",
		"-maxConcurrentRequests=10",
		"-dryRun",
	}, cmd)
}

func TestRun_authConfigPath(t *testing.T) {
	const externalPath = "/etc/vmauth/external.yml"
	for _, tt := range []struct {
		name      string
		opts      []testcontainers.ContainerCustomizer
		wantError bool
	}{
		{
			name: "overridden-typed-config",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithUser("alice", "secret", backendURL),
				testcontainers.WithCmdArgs("--auth.config", externalPath),
			},
			wantError: true,
		},
		{
			name: "removed-raw-config",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithAuthConfigFile("testdata/auth.yml"),
				testcontainers.WithCmd("-dryRun"),
			},
			wantError: true,
		},
		{
			name: "retained-via-entrypoint",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithUser("alice", "secret", backendURL),
				testcontainers.WithCmd("-dryRun"),
				testcontainers.WithEntrypoint("/vmauth-prod", "-auth.config="+authConfigPath),
			},
		},
		{
			name: "retained-via-environment",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithAuthConfig(strings.NewReader("{}")),
				testcontainers.WithCmd("-envflag.enable", "-dryRun"),
				testcontainers.WithEnv(map[string]string{"auth_config": authConfigPath}),
			},
		},
		{
			name: "external-config-without-module-config-options",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithCmd("-auth.config="+externalPath, "-dryRun"),
				testcontainers.WithFiles(testcontainers.ContainerFile{
					HostFilePath: "testdata/auth.yml", ContainerFilePath: externalPath, FileMode: 0o644,
				}),
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmauth.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			if tt.wantError {
				require.ErrorContains(t, err, "module configuration requires -auth.config="+authConfigPath)
				require.Nil(t, ctr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestRun_typedConfig(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmauth.Run(ctx, testImage,
		vmauth.WithUser("alice", "secret", backendURL),
		vmauth.WithUser("bob", "", backendURL, backendURL+"/"),
		vmauth.WithBearerToken("token", backendURL),
		// Same username as the bearer token, but a non-empty password.
		vmauth.WithUser("token", "secret", backendURL),
		// "%" is escaped so that vmauth does not expand the placeholder.
		vmauth.WithUser("carol", "p%{HOME}q", backendURL+"/a%20b"),
		vmauth.WithUnauthorizedUser("http://old-backend"),
		vmauth.WithUnauthorizedUser(backendURL),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	config := vmtest.ReadFile(t, ctr, authConfigPath)
	require.NotContains(t, config, "%")
	require.JSONEq(t, `{
		"users": [
			{"username": "alice", "password": "secret", "url_prefix": ["http://vmsingle:8428"]},
			{"username": "bob", "url_prefix": ["http://vmsingle:8428", "http://vmsingle:8428/"]},
			{"bearer_token": "token", "url_prefix": ["http://vmsingle:8428"]},
			{"username": "token", "password": "secret", "url_prefix": ["http://vmsingle:8428"]},
			{"username": "carol", "password": "p%{HOME}q", "url_prefix": ["http://vmsingle:8428/a%20b"]}
		],
		"unauthorized_user": {"url_prefix": ["http://vmsingle:8428"]}
	}`, config)
}

func TestRun_withVMSingleBackend(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	backend, err := vmsingle.Run(ctx, vmsingleImage, network.WithNetwork([]string{"vmsingle"}, nw))
	testcontainers.CleanupContainer(t, backend)
	require.NoError(t, err)

	// runVMAuth starts a vmauth container on the backend network and returns
	// its endpoint.
	runVMAuth := func(t *testing.T, opts ...testcontainers.ContainerCustomizer) string {
		t.Helper()

		opts = append(opts, network.WithNetwork([]string{"vmauth"}, nw))

		ctr, err := vmauth.Run(ctx, testImage, opts...)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)

		return vmtest.URL(t, ctr.HTTPEndpoint)
	}

	// requireExported flushes the backend and checks that the sample can be
	// read through vmauth with the given credentials.
	requireExported := func(t *testing.T, endpoint, name string, value float64, auth ...vmtest.RequestOption) {
		t.Helper()

		require.NoError(t, backend.ForceFlush(ctx))

		series := vmtest.Export(t, endpoint, name, auth...)
		require.Len(t, series, 1)
		require.Equal(t, []float64{value}, series[0].Values)
	}

	t.Run("users", func(t *testing.T) {
		endpoint := runVMAuth(t,
			vmauth.WithUser("alice", "secret", backendURL),
			// A trailing slash in the URL prefix is fine.
			vmauth.WithBearerToken("token", backendURL+"/"),
			// The credentials are passed verbatim: vmauth does not replace
			// the placeholder with the value of the environment variable.
			vmauth.WithUser("env", "p%{TC_VMAUTH_SECRET}q", backendURL),
			testcontainers.WithEnv(map[string]string{"TC_VMAUTH_SECRET": "expanded"}),
		)

		data := sample("tc_vmauth_users", 42)

		// Without an unauthorized user, a request without credentials is
		// rejected.
		status, body := vmtest.Do(t, http.MethodPost, endpoint+"/api/v1/import/prometheus", vmtest.WithBody("", data))
		require.Equal(t, http.StatusUnauthorized, status)
		require.Contains(t, body, missingAuthBody)

		vmtest.ImportPrometheus(t, endpoint, data, basicAuth("alice", "secret"))

		for name, auth := range map[string]vmtest.RequestOption{
			"basic":           basicAuth("alice", "secret"),
			"bearer":          bearerAuth("token"),
			"bearer-as-basic": basicAuth("token", ""),
			"placeholder":     basicAuth("env", "p%{TC_VMAUTH_SECRET}q"),
		} {
			t.Run(name, func(t *testing.T) {
				requireExported(t, endpoint, "tc_vmauth_users", 42, auth)
			})
		}
	})

	t.Run("unauthorized-user", func(t *testing.T) {
		endpoint := runVMAuth(t, vmauth.WithUnauthorizedUser(backendURL))

		vmtest.ImportPrometheus(t, endpoint, sample("tc_vmauth_unauthorized", 7))
		requireExported(t, endpoint, "tc_vmauth_unauthorized", 7)
	})

	t.Run("auth-config", func(t *testing.T) {
		// A config that the typed options cannot build: the writer can only
		// import, and requests without credentials can only export.
		const authConfig = `users:
  - username: writer
    password: pass
    url_map:
      - src_paths: ["/api/v1/import/prometheus"]
        url_prefix: "http://vmsingle:8428"
unauthorized_user:
  url_map:
    - src_paths: ["/api/v1/export"]
      url_prefix: "http://vmsingle:8428"
`
		endpoint := runVMAuth(t, vmauth.WithAuthConfig(strings.NewReader(authConfig)))

		data := sample("tc_vmauth_raw", 5)

		status, body := vmtest.Do(t, http.MethodPost, endpoint+"/api/v1/import/prometheus", vmtest.WithBody("", data))
		require.Equal(t, http.StatusUnauthorized, status)
		require.Contains(t, body, missingAuthBody)

		vmtest.ImportPrometheus(t, endpoint, data, basicAuth("writer", "pass"))
		requireExported(t, endpoint, "tc_vmauth_raw", 5)
	})

	t.Run("auth-config-file", func(t *testing.T) {
		endpoint := runVMAuth(t, vmauth.WithAuthConfig(strings.NewReader("{}")), vmauth.WithAuthConfigFile("testdata/auth.yml"))

		vmtest.ImportPrometheus(t, endpoint, sample("tc_vmauth_file", 9), bearerAuth("file-token"))
		requireExported(t, endpoint, "tc_vmauth_file", 9, bearerAuth("file-token"))
	})
}

func TestWithAuthConfig_reuse(t *testing.T) {
	const contents = "users: []\n"
	config := vmauth.WithAuthConfig(strings.NewReader(contents))
	for range 2 {
		ctr, err := vmauth.Run(context.Background(), testImage, config)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		require.Equal(t, contents, vmtest.ReadFile(t, ctr, authConfigPath))
	}
}

func TestRun_invalidAuthConfig(t *testing.T) {
	ctx := context.Background()

	// vmauth rejects unknown fields and exits at startup.
	ctr, err := vmauth.Run(ctx, testImage, vmauth.WithAuthConfig(strings.NewReader("users:\n  - unknown_field: 1\n")))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmauth")
	require.ErrorContains(t, err, "exited with code 255")
	require.ErrorContains(t, err, "unknown_field")
	require.NotNil(t, ctr)
}

func TestRun_invalidOptions(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		{
			name:    "nil-auth-config",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithAuthConfig(nil)},
			wantErr: "auth config reader must not be nil",
		},
		{
			name:    "empty-auth-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithAuthConfigFile("")},
			wantErr: "auth config file path must not be empty",
		},
		{
			name:    "missing-auth-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithAuthConfigFile("testdata/missing.yml")},
			wantErr: "auth config file: stat testdata/missing.yml",
		},
		{
			name:    "auth-config-file-is-directory",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithAuthConfigFile("testdata")},
			wantErr: `auth config file: "testdata" is a directory`,
		},
		{
			name: "auth-config-and-user",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithAuthConfig(strings.NewReader("users: []")),
				vmauth.WithUser("alice", "secret", backendURL),
			},
			wantErr: "WithAuthConfig and WithAuthConfigFile cannot be combined with",
		},
		{
			name: "bearer-token-and-auth-config-file",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithBearerToken("example-bearer-secret", backendURL),
				vmauth.WithAuthConfigFile("testdata/auth.yml"),
			},
			wantErr: "WithAuthConfig and WithAuthConfigFile cannot be combined with",
		},
		{
			name: "unauthorized-user-and-auth-config",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithUnauthorizedUser(backendURL),
				vmauth.WithAuthConfig(strings.NewReader("users: []")),
			},
			wantErr: "WithAuthConfig and WithAuthConfigFile cannot be combined with",
		},
		{
			name:    "unauthorized-user-without-url",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithUnauthorizedUser()},
			wantErr: "unauthorized user: at least one url prefix is required",
		},
		{
			name:    "user-without-username",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithUser("", "secret", backendURL)},
			wantErr: "user: username must not be empty",
		},
		{
			name:    "user-without-url",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithUser("alice", "secret")},
			wantErr: `user: at least one url prefix is required`,
		},
		{
			name: "duplicate-user",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithUser("alice", "secret", backendURL),
				vmauth.WithUser("alice", "secret", backendURL),
			},
			wantErr: "duplicate credentials for users[0]",
		},
		{
			// vmauth identifies basic auth users by "username:password".
			name: "users-with-same-basic-auth-string",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithUser("a:b", "c", backendURL),
				vmauth.WithUser("a", "b:c", backendURL),
			},
			wantErr: "duplicate credentials for users[0]",
		},
		{
			// vmauth accepts a bearer token as basic auth with an empty password.
			name: "user-and-bearer-token-with-same-credentials",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithUser("example-bearer-secret", "", backendURL),
				vmauth.WithBearerToken("example-bearer-secret", backendURL),
			},
			wantErr: "duplicate credentials for users[0]",
		},
		{
			name: "bearer-token-and-user-with-same-credentials",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithBearerToken("example-bearer-secret", backendURL),
				vmauth.WithUser("example-bearer-secret", "", backendURL),
			},
			wantErr: "duplicate credentials for users[0]",
		},
		{
			name:    "bearer-token-empty",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithBearerToken("", backendURL)},
			wantErr: "bearer token: token must not be empty",
		},
		{
			name:    "bearer-token-without-url",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithBearerToken("example-bearer-secret")},
			wantErr: `user: at least one url prefix is required`,
		},
		{
			name: "duplicate-bearer-token",
			opts: []testcontainers.ContainerCustomizer{
				vmauth.WithBearerToken("example-bearer-secret", backendURL),
				vmauth.WithBearerToken("example-bearer-secret", backendURL),
			},
			wantErr: "duplicate credentials for users[0]",
		},
		{
			name:    "user-without-password-invalid-url",
			opts:    []testcontainers.ContainerCustomizer{vmauth.WithUser("alice", "", "vmsingle:8428")},
			wantErr: `user: invalid url prefix[0]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmauth.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmauth: "+tt.wantErr)
			require.NotContains(t, err.Error(), "example-bearer-secret")
			require.Nil(t, ctr)
		})
	}
}

func TestRun_invalidURLPrefix(t *testing.T) {
	for _, tt := range []struct {
		name   string
		prefix string
	}{
		{"no-scheme", "vmsingle:8428"},
		{"unsupported-scheme", "ftp://vmsingle:8428"},
		{"no-host", "http:///api"},
		{"invalid-port", "http://vmsingle:port"},
		{"userinfo-unsupported-scheme", "ftp://admin:s3cr3t@vmsingle:8428"},
		{"userinfo-no-scheme", "admin:s3cr3t@vmsingle:8428"},
		{"userinfo-invalid-port", "http://admin:s3cr3t@vmsingle:port"},
		{"userinfo-invalid-escape", "http://admin:s3cr3t%zz@vmsingle:8428"},
		{"userinfo-unescaped-slash", "http://admin:s3/cr3t@vmsingle:8428"},
		{"query-token-invalid-port", "https://backend:bad/?token=s3cr3t"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmauth.Run(context.Background(), testImage, vmauth.WithUnauthorizedUser(backendURL, tt.prefix))
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmauth: unauthorized user: invalid url prefix[1]")
			require.NotContains(t, err.Error(), tt.prefix)
			require.Nil(t, ctr)
		})
	}
}

// probeCmd runs vmauth.Run with the given options and a customizer that
// captures the container command and aborts before any container is created.
func probeCmd(t *testing.T, opts ...testcontainers.ContainerCustomizer) []string {
	t.Helper()

	errProbe := errors.New("probe")

	var cmd []string
	opts = append(opts, testcontainers.CustomizeRequestOption(func(req *testcontainers.GenericContainerRequest) error {
		cmd = slices.Clone(req.Cmd)
		return errProbe
	}))

	ctr, err := vmauth.Run(context.Background(), testImage, opts...)
	require.ErrorIs(t, err, errProbe)
	require.Nil(t, ctr)

	return cmd
}

// sample returns a sample in the Prometheus text exposition format. It is
// timestamped a few seconds in the past, because an export without an "end"
// argument misses a sample timestamped in the current second.
func sample(name string, value int) string {
	return fmt.Sprintf("%s %d %d\n", name, value, time.Now().Add(-5*time.Second).UnixMilli())
}

func basicAuth(username, password string) vmtest.RequestOption {
	return vmtest.WithHeader("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(username+":"+password)))
}

// bearerAuth sends the token as a bearer token.
func bearerAuth(token string) vmtest.RequestOption {
	return vmtest.WithHeader("Authorization", "Bearer "+token)
}
