package config

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/internal/core/bootstrap"
)

const (
	tcpDockerHost1234  = "tcp://127.0.0.1:1234"
	tcpDockerHost33293 = "tcp://127.0.0.1:33293"
	tcpDockerHost4711  = "tcp://127.0.0.1:4711"
)

// unset environment variables to avoid side effects
// execute this function before each test
func resetTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TESTCONTAINERS_HUB_IMAGE_NAME_PREFIX", "")
	t.Setenv("TESTCONTAINERS_SESSION_ID", "")
	t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "")
	t.Setenv("TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED", "")
	t.Setenv("RYUK_VERBOSE", "")
	t.Setenv("RYUK_RECONNECTION_TIMEOUT", "")
	t.Setenv("RYUK_CONNECTION_TIMEOUT", "")
	t.Setenv("RYUK_REQUEST_TIMEOUT", "")
	t.Setenv("TESTCONTAINERS_RYUK_REQUEST_TIMEOUT", "")
	t.Setenv("TESTCONTAINERS_PROVIDER", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("AppData", "")

	originalSystemConfigDir := darwinSystemConfigDir
	darwinSystemConfigDir = t.TempDir()
	t.Cleanup(func() {
		darwinSystemConfigDir = originalSystemConfigDir
	})
}

func TestReadConfig(t *testing.T) {
	resetTestEnv(t)

	t.Run("Config is read just once", func(t *testing.T) {
		t.Cleanup(Reset)

		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "") // Windows support
		t.Setenv("DOCKER_HOST", "")
		t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
		t.Setenv("TESTCONTAINERS_PROVIDER", "podman")

		config := Read()

		expected := Config{
			SessionID:    bootstrap.SessionID(),
			RyukDisabled: true,
			Host:         "", // docker socket is empty at the properties file
			Provider:     "podman",
		}

		require.Equal(t, expected, config)

		t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "false")

		config = Read()
		assert.Equal(t, expected, config)
	})
}

func TestReadTCConfig(t *testing.T) {
	resetTestEnv(t)

	const defaultHubPrefix string = "registry.mycompany.com/mirror"

	t.Run("HOME is not set", func(t *testing.T) {
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "") // Windows support

		config := read()

		expected := Config{
			SessionID: bootstrap.SessionID(),
		}

		assert.Equal(t, expected, config)
	})

	t.Run("HOME is not set - TESTCONTAINERS_ env is set", func(t *testing.T) {
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "") // Windows support
		t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
		t.Setenv("TESTCONTAINERS_HUB_IMAGE_NAME_PREFIX", defaultHubPrefix)
		t.Setenv("TESTCONTAINERS_SESSION_ID", "foo")
		t.Setenv("TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED", "true")
		t.Setenv("RYUK_RECONNECTION_TIMEOUT", "13s")
		t.Setenv("RYUK_CONNECTION_TIMEOUT", "12s")
		t.Setenv("RYUK_REQUEST_TIMEOUT", "14s")
		t.Setenv("TESTCONTAINERS_PROVIDER", "docker")

		config := read()

		expected := Config{
			HubImageNamePrefix:      defaultHubPrefix,
			SessionID:               "foo",
			RyukDisabled:            true,
			RyukPrivileged:          true,
			Host:                    "", // docker socket is empty at the properties file
			RyukReconnectionTimeout: 13 * time.Second,
			RyukConnectionTimeout:   12 * time.Second,
			RyukRequestTimeout:      14 * time.Second,
			Provider:                "docker",
		}

		assert.Equal(t, expected, config)
	})

	t.Run("HOME does not contain TC props file", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("HOME", tmpDir)
		t.Setenv("USERPROFILE", tmpDir) // Windows support

		config := read()

		expected := Config{
			SessionID: bootstrap.SessionID(),
		}

		assert.Equal(t, expected, config)
	})

	t.Run("HOME does not contain TC props file - DOCKER_HOST env is set", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("HOME", tmpDir)
		t.Setenv("USERPROFILE", tmpDir) // Windows support
		t.Setenv("DOCKER_HOST", tcpDockerHost33293)

		config := read()
		expected := Config{
			Host:      "", // the config does not read env var `DOCKER_HOST`, that's why `Host` it's empty
			SessionID: bootstrap.SessionID(),
		}

		assert.Equal(t, expected, config)
	})

	t.Run("HOME does not contain TC props file - TESTCONTAINERS_ env is set", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("HOME", tmpDir)
		t.Setenv("USERPROFILE", tmpDir) // Windows support
		t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
		t.Setenv("TESTCONTAINERS_HUB_IMAGE_NAME_PREFIX", defaultHubPrefix)
		t.Setenv("TESTCONTAINERS_SESSION_ID", "foo")
		t.Setenv("TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED", "true")
		t.Setenv("RYUK_VERBOSE", "true")
		t.Setenv("RYUK_RECONNECTION_TIMEOUT", "13s")
		t.Setenv("RYUK_CONNECTION_TIMEOUT", "12s")
		t.Setenv("RYUK_REQUEST_TIMEOUT", "14s")

		config := read()
		expected := Config{
			HubImageNamePrefix:      defaultHubPrefix,
			SessionID:               "foo",
			RyukDisabled:            true,
			RyukPrivileged:          true,
			RyukVerbose:             true,
			RyukReconnectionTimeout: 13 * time.Second,
			RyukConnectionTimeout:   12 * time.Second,
			RyukRequestTimeout:      14 * time.Second,
		}

		assert.Equal(t, expected, config)
	})

	t.Run("HOME contains TC properties file", func(t *testing.T) {
		defaultRyukConnectionTimeout := 60 * time.Second
		defaultRyukReconnectionTimeout := 10 * time.Second
		defaultConfig := Config{
			SessionID:               bootstrap.SessionID(),
			RyukConnectionTimeout:   defaultRyukConnectionTimeout,
			RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
		}

		tests := []struct {
			name     string
			content  string
			env      map[string]string
			expected Config
		}{
			{
				"Single Docker host with spaces",
				"docker.host = " + tcpDockerHost33293,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					Host:                    tcpDockerHost33293,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"Multiple docker host entries, last one wins",
				`docker.host = ` + tcpDockerHost33293 + `
	docker.host = ` + tcpDockerHost4711 + `
	`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					Host:                    tcpDockerHost4711,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"Multiple docker host entries, last one wins, with TLS",
				`docker.host = ` + tcpDockerHost33293 + `
	docker.host = ` + tcpDockerHost4711 + `
	docker.host = ` + tcpDockerHost1234 + `
	docker.tls.verify = 1
	`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					Host:                    tcpDockerHost1234,
					TLSVerify:               1,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"Empty file",
				"",
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"Non-valid properties are ignored",
				`foo = bar
	docker.host = ` + tcpDockerHost1234 + `
			`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					Host:                    tcpDockerHost1234,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"Single Docker host without spaces",
				"docker.host=" + tcpDockerHost33293,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					Host:                    tcpDockerHost33293,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"Comments are ignored",
				`#docker.host=` + tcpDockerHost33293,
				map[string]string{},
				defaultConfig,
			},
			{
				"Multiple docker host entries, last one wins, with TLS and cert path",
				`#docker.host = ` + tcpDockerHost33293 + `
	docker.host = ` + tcpDockerHost4711 + `
	docker.host = ` + tcpDockerHost1234 + `
	docker.cert.path=/tmp/certs`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					Host:                    tcpDockerHost1234,
					CertPath:                "/tmp/certs",
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk disabled using properties",
				`ryuk.disabled=true`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukDisabled:            true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk container privileged using properties",
				`ryuk.container.privileged=true`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukPrivileged:          true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk container timeouts configured using properties",
				`ryuk.connection.timeout=12s
	ryuk.reconnection.timeout=13s
	ryuk.request.timeout=14s`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukReconnectionTimeout: 13 * time.Second,
					RyukConnectionTimeout:   12 * time.Second,
					RyukRequestTimeout:      14 * time.Second,
				},
			},
			{
				"With Ryuk container timeouts configured using env vars",
				``,
				map[string]string{
					"RYUK_RECONNECTION_TIMEOUT": "13s",
					"RYUK_CONNECTION_TIMEOUT":   "12s",
					"RYUK_REQUEST_TIMEOUT":      "14s",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukReconnectionTimeout: 13 * time.Second,
					RyukConnectionTimeout:   12 * time.Second,
					RyukRequestTimeout:      14 * time.Second,
				},
			},
			{
				"With Ryuk container timeouts configured using env vars and properties. Env var wins",
				`ryuk.connection.timeout=22s
	ryuk.reconnection.timeout=23s
	ryuk.request.timeout=24s`,
				map[string]string{
					"RYUK_RECONNECTION_TIMEOUT": "13s",
					"RYUK_CONNECTION_TIMEOUT":   "12s",
					"RYUK_REQUEST_TIMEOUT":      "14s",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukReconnectionTimeout: 13 * time.Second,
					RyukConnectionTimeout:   12 * time.Second,
					RyukRequestTimeout:      14 * time.Second,
				},
			},
			{
				"With Ryuk verbose configured using properties",
				`ryuk.verbose=true`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukVerbose:             true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk disabled using an env var",
				``,
				map[string]string{
					"TESTCONTAINERS_RYUK_DISABLED": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukDisabled:            true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk container privileged using an env var",
				``,
				map[string]string{
					"TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukPrivileged:          true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk disabled using an env var and properties. Env var wins (0)",
				`ryuk.disabled=true`,
				map[string]string{
					"TESTCONTAINERS_RYUK_DISABLED": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukDisabled:            true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk disabled using an env var and properties. Env var wins (1)",
				`ryuk.disabled=false`,
				map[string]string{
					"TESTCONTAINERS_RYUK_DISABLED": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukDisabled:            true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk disabled using an env var and properties. Env var wins (2)",
				`ryuk.disabled=true`,
				map[string]string{
					"TESTCONTAINERS_RYUK_DISABLED": "false",
				},
				defaultConfig,
			},
			{
				"With Ryuk disabled using an env var and properties. Env var wins (3)",
				`ryuk.disabled=false`,
				map[string]string{
					"TESTCONTAINERS_RYUK_DISABLED": "false",
				},
				defaultConfig,
			},
			{
				"With Ryuk verbose using an env var and properties. Env var wins (0)",
				`ryuk.verbose=true`,
				map[string]string{
					"RYUK_VERBOSE": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukVerbose:             true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk verbose using an env var and properties. Env var wins (1)",
				`ryuk.verbose=false`,
				map[string]string{
					"RYUK_VERBOSE": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukVerbose:             true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk verbose using an env var and properties. Env var wins (2)",
				`ryuk.verbose=true`,
				map[string]string{
					"RYUK_VERBOSE": "false",
				},
				defaultConfig,
			},
			{
				"With Ryuk verbose using an env var and properties. Env var wins (3)",
				`ryuk.verbose=false`,
				map[string]string{
					"RYUK_VERBOSE": "false",
				},
				defaultConfig,
			},
			{
				"With Ryuk container privileged using an env var and properties. Env var wins (0)",
				`ryuk.container.privileged=true`,
				map[string]string{
					"TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukPrivileged:          true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk container privileged using an env var and properties. Env var wins (1)",
				`ryuk.container.privileged=false`,
				map[string]string{
					"TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED": "true",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					RyukPrivileged:          true,
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Ryuk container privileged using an env var and properties. Env var wins (2)",
				`ryuk.container.privileged=true`,
				map[string]string{
					"TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED": "false",
				},
				defaultConfig,
			},
			{
				"With Ryuk container privileged using an env var and properties. Env var wins (3)",
				`ryuk.container.privileged=false`,
				map[string]string{
					"TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED": "false",
				},
				defaultConfig,
			},
			{
				"With TLS verify using properties when value is wrong",
				`ryuk.container.privileged=false
				docker.tls.verify = ERROR`,
				map[string]string{
					"TESTCONTAINERS_RYUK_DISABLED":             "true",
					"TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED": "true",
				},
				Config{
					SessionID:      bootstrap.SessionID(),
					RyukDisabled:   true,
					RyukPrivileged: true,
				},
			},
			{
				"With Ryuk disabled using an env var and properties. Env var does not win because it's not a boolean value",
				`ryuk.disabled=false`,
				map[string]string{
					"TESTCONTAINERS_RYUK_DISABLED": "foo",
				},
				defaultConfig,
			},
			{
				"With Ryuk container privileged using an env var and properties. Env var does not win because it's not a boolean value",
				`ryuk.container.privileged=false`,
				map[string]string{
					"TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED": "foo",
				},
				defaultConfig,
			},
			{
				"With Hub image name prefix set as a property",
				`hub.image.name.prefix=` + defaultHubPrefix + `/props/`,
				map[string]string{},
				Config{
					SessionID:               bootstrap.SessionID(),
					HubImageNamePrefix:      defaultHubPrefix + "/props/",
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Hub image name prefix set as env var",
				``,
				map[string]string{
					"TESTCONTAINERS_HUB_IMAGE_NAME_PREFIX": defaultHubPrefix + "/env/",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					HubImageNamePrefix:      defaultHubPrefix + "/env/",
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Hub image name prefix set as env var and properties: Env var wins",
				`hub.image.name.prefix=` + defaultHubPrefix + `/props/`,
				map[string]string{
					"TESTCONTAINERS_HUB_IMAGE_NAME_PREFIX": defaultHubPrefix + "/env/",
				},
				Config{
					SessionID:               bootstrap.SessionID(),
					HubImageNamePrefix:      defaultHubPrefix + "/env/",
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			//
			{
				"With Session ID set as a property",
				`session.id=foo`,
				map[string]string{},
				Config{
					SessionID:               "foo",
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Provider set as property",
				`provider=podman`,
				map[string]string{},
				Config{
					Provider:                "podman",
					SessionID:               bootstrap.SessionID(),
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Session ID set using an env var and properties. Env var wins",
				`session.id=bar`,
				map[string]string{
					"TESTCONTAINERS_SESSION_ID": "foo",
				},
				Config{
					SessionID:               "foo",
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Provider set as env var",
				``,
				map[string]string{
					"TESTCONTAINERS_PROVIDER": "podman",
				},
				Config{
					Provider:                "podman",
					SessionID:               bootstrap.SessionID(),
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
			{
				"With Provider set as env var and properties: Env var wins",
				`provider=docker`,
				map[string]string{
					"TESTCONTAINERS_PROVIDER": "podman",
				},
				Config{
					Provider:                "podman",
					SessionID:               bootstrap.SessionID(),
					RyukConnectionTimeout:   defaultRyukConnectionTimeout,
					RyukReconnectionTimeout: defaultRyukReconnectionTimeout,
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				tmpDir := t.TempDir()
				t.Setenv("HOME", tmpDir)
				t.Setenv("USERPROFILE", tmpDir) // Windows support
				for k, v := range tt.env {
					t.Setenv(k, v)
				}
				err := os.WriteFile(filepath.Join(tmpDir, ".testcontainers.properties"), []byte(tt.content), 0o600)
				require.NoErrorf(t, err, "Failed to create the file")

				//
				config := read()

				assert.Equal(t, tt.expected, config, "Configuration doesn't not match")
			})
		}
	})
}

func TestReadTCConfigFromStandardLocation(t *testing.T) {
	resetTestEnv(t)

	// setupUserConfig sets up an isolated home and user config directory for
	// the current OS and returns both.
	setupUserConfig := func(t *testing.T) (home, configDir string) {
		t.Helper()

		home = t.TempDir()
		t.Setenv("USERPROFILE", home)

		if runtime.GOOS == "windows" {
			configDir = t.TempDir()
			t.Setenv("AppData", configDir)
			return home, configDir
		}

		t.Setenv("HOME", home)

		if runtime.GOOS == "darwin" {
			configDir = filepath.Join(home, "Library", "Application Support")
		} else {
			t.Setenv("XDG_CONFIG_HOME", "")
			configDir = filepath.Join(home, ".config")
		}

		return home, configDir
	}

	t.Run("properties file in user config directory", func(t *testing.T) {
		for _, fileName := range []string{"testcontainers.properties", "testcontainer.properties"} {
			t.Run(fileName, func(t *testing.T) {
				_, configDir := setupUserConfig(t)
				require.NoError(t, os.MkdirAll(configDir, 0o755))

				path := filepath.Join(configDir, fileName)
				require.NoError(t, os.WriteFile(path, []byte("provider=podman"), 0o600))

				config := read()
				assert.Equal(t, "podman", config.Provider)
			})
		}
	})

	t.Run("XDG_CONFIG_HOME takes precedence over HOME", func(t *testing.T) {
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			t.Skip("XDG_CONFIG_HOME is only used on Unix-like systems other than macOS")
		}

		xdgConfigHome := t.TempDir()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", xdgConfigHome)

		require.NoError(t, os.WriteFile(filepath.Join(xdgConfigHome, "testcontainer.properties"), []byte("provider=podman"), 0o600))
		require.NoError(t, os.MkdirAll(filepath.Join(home, ".config"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(home, ".config", "testcontainer.properties"), []byte("provider=docker"), 0o600))

		config := read()
		assert.Equal(t, "podman", config.Provider)
	})

	t.Run("standard location takes precedence over legacy file", func(t *testing.T) {
		home, configDir := setupUserConfig(t)
		require.NoError(t, os.MkdirAll(configDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(configDir, "testcontainers.properties"), []byte("provider=podman"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(home, ".testcontainers.properties"), []byte("provider=docker"), 0o600))

		config := read()
		assert.Equal(t, "podman", config.Provider)
	})

	t.Run("legacy location is still supported", func(t *testing.T) {
		home, _ := setupUserConfig(t)
		require.NoError(t, os.WriteFile(filepath.Join(home, ".testcontainers.properties"), []byte("provider=podman"), 0o600))

		config := read()
		assert.Equal(t, "podman", config.Provider)
	})
}

func TestFindPropertiesFileReportsInspectionErrors(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires a non-root Unix user to trigger a permission error")
	}

	resetTestEnv(t)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	var restrictedDir string
	if runtime.GOOS == "darwin" {
		// On macOS os.UserConfigDir uses $HOME/Library/Application Support and
		// ignores XDG_CONFIG_HOME.
		restrictedDir = filepath.Join(home, "Library", "Application Support")
		require.NoError(t, os.MkdirAll(restrictedDir, 0o755))
		require.NoError(t, os.Chmod(restrictedDir, 0o000))
	} else {
		restrictedDir = filepath.Join(t.TempDir(), "restricted")
		require.NoError(t, os.Mkdir(restrictedDir, 0o000))
		t.Setenv("XDG_CONFIG_HOME", restrictedDir)
	}
	t.Cleanup(func() {
		_ = os.Chmod(restrictedDir, 0o755)
	})

	require.NoError(t, os.WriteFile(filepath.Join(home, ".testcontainers.properties"), []byte("provider=podman"), 0o600))

	r, w, err := os.Pipe()
	require.NoError(t, err)

	originalStdout := os.Stdout
	os.Stdout = w
	config := read()
	os.Stdout = originalStdout
	require.NoError(t, w.Close())

	out, err := io.ReadAll(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())

	assert.Equal(t, "podman", config.Provider)
	assert.Contains(t, string(out), "could not inspect testcontainers properties file")
}

func TestValidateSessionID(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		tests := []struct {
			name      string
			sessionID string
		}{
			{"generated", bootstrap.SessionID()},
			{"alphanumeric", "session42"},
			{"with-hyphens", "ci-pipeline-42"},
			{"with-underscores", "ci_pipeline_42"},
			{"with-dots", "ci.pipeline.42"},
			{"uuid", "9e0f4a1a-9c1e-4b7f-9d6a-2f1c3b4d5e6f"},
			{"single-char", "a"},
			{"max-length", strings.Repeat("a", maxContainerNameLen-len(reaperNamePrefix))},
			// the resulting container name is prefixed, so a session ID starting with
			// punctuation still produces a valid name, e.g. "reaper__session".
			{"leading-hyphen", "-session"},
			{"leading-dot", ".session"},
			{"leading-underscore", "_session"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				require.NoError(t, validateSessionID(tt.sessionID))
			})
		}
	})

	t.Run("invalid", func(t *testing.T) {
		tests := []struct {
			name      string
			sessionID string
		}{
			{"empty", ""},
			{"slash", "team/ci"},
			{"space", "team ci"},
			{"colon", "team:ci"},
			{"too-long", strings.Repeat("a", maxContainerNameLen-len(reaperNamePrefix)+1)},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				require.Error(t, validateSessionID(tt.sessionID))
			})
		}
	})
}

func TestReadConfigSessionIDValidation(t *testing.T) {
	resetTestEnv(t)

	t.Run("env/invalid/panics", func(t *testing.T) {
		t.Cleanup(Reset)

		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "") // Windows support
		t.Setenv("TESTCONTAINERS_SESSION_ID", "team/ci")

		require.PanicsWithValue(t,
			`invalid TESTCONTAINERS_SESSION_ID value "team/ci": must contain only alphanumeric characters, dots, hyphens and underscores`,
			func() { read() },
		)
	})

	t.Run("env/valid/is-used", func(t *testing.T) {
		t.Cleanup(Reset)

		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "") // Windows support
		t.Setenv("TESTCONTAINERS_SESSION_ID", "ci-pipeline-42")

		require.Equal(t, "ci-pipeline-42", read().SessionID)
	})

	t.Run("properties/invalid/panics", func(t *testing.T) {
		t.Cleanup(Reset)

		tmpDir := t.TempDir()
		t.Setenv("HOME", tmpDir)
		t.Setenv("USERPROFILE", tmpDir) // Windows support

		err := os.WriteFile(filepath.Join(tmpDir, ".testcontainers.properties"), []byte("session.id=team/ci"), 0o600)
		require.NoError(t, err)

		require.PanicsWithValue(t,
			`invalid session.id property value "team/ci": must contain only alphanumeric characters, dots, hyphens and underscores`,
			func() { read() },
		)
	})

	t.Run("not-set/falls-back-to-generated", func(t *testing.T) {
		t.Cleanup(Reset)

		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "") // Windows support

		require.Equal(t, bootstrap.SessionID(), read().SessionID)
	})
}
