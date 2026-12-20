package vmanomaly_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmanomaly"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	testImage = "victoriametrics/vmanomaly:v1.33.2"

	// configPath is the path inside the container where the module copies
	// the vmanomaly config to.
	configPath = "/etc/vmanomaly/config.yaml"
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmanomaly.Run(ctx, testImage, vmanomaly.WithConfig(strings.NewReader("preset: ui\n")), vmanomaly.WithAcceptEULA())
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	// vmtest.Get fails the test unless the server answers with 200.
	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	vmtest.Get(t, endpoint+"/health")

	metricsURL := vmtest.URL(t, ctr.MetricsURL)
	require.Equal(t, endpoint+"/metrics", metricsURL)
	require.Contains(t, vmtest.Get(t, metricsURL), "vmanomaly_version_info{")

	// The command is the path of the config, followed by the flags.
	inspect, err := ctr.Inspect(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{configPath, "--eula"}, []string(inspect.Config.Cmd))

	require.Equal(t, "preset: ui\n", vmtest.ReadFile(t, ctr, configPath))
}

func TestWithDryRun(t *testing.T) {
	ctx := context.Background()
	t.Run("valid-config", func(t *testing.T) {
		ctr, err := vmanomaly.Run(ctx, testImage, vmanomaly.WithConfig(strings.NewReader("preset: ui\n")), vmanomaly.WithDryRun())
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Zero(t, state.ExitCode)
	})
	t.Run("invalid-config", func(t *testing.T) {
		ctr, err := vmanomaly.Run(ctx, testImage,
			testcontainers.WithCmdArgs("-dryRun=true"), vmanomaly.WithConfig(strings.NewReader("invalid: [")),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.ErrorContains(t, err, "configuration check failed with exit code")
	})
	t.Run("entrypoint", func(t *testing.T) {
		ctr, err := vmanomaly.Run(ctx, testImage,
			testcontainers.WithEntrypoint("python", "-m", "src.vmanomaly", "--dryRun=true"),
			vmanomaly.WithConfig(strings.NewReader("preset: ui\n")),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		require.False(t, ctr.IsRunning())
	})
	t.Run("disabled", func(t *testing.T) {
		ctr, err := vmanomaly.Run(ctx, testImage,
			testcontainers.WithEntrypoint("python", "-m", "src.vmanomaly", "--dryRun"),
			testcontainers.WithCmdArgs("--dryRun=false"),
		)
		require.Nil(t, ctr)
		require.ErrorContains(t, err, "WithAcceptEULA")
	})
}

func TestRun_withConfig(t *testing.T) {
	ctx := context.Background()

	// The config moves the HTTP server to another port. The test exposes and
	// probes that port with the options that the godoc of Run names: Run
	// returns without an error only if vmanomaly uses this config.
	const (
		config = "preset: ui\nserver:\n  port: 8491\n"
		port   = "8491/tcp"
	)

	ctr, err := vmanomaly.Run(ctx, testImage,
		vmanomaly.WithAcceptEULA(),
		vmanomaly.WithConfig(strings.NewReader(config)),
		testcontainers.WithExposedPorts(port),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/health").WithPort(port)),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.Equal(t, config, vmtest.ReadFile(t, ctr, configPath))

	vmtest.Get(t, vmtest.PortEndpoint(t, ctr, port)+"/health")
}

func TestRun_withConfigFile(t *testing.T) {
	ctx := context.Background()

	// Only its owner can read the host file. vmanomaly does not run as root
	// and could not read a copy with the same mode, so the module copies the
	// file with the 0644 mode.
	config := "preset: ui\nsettings:\n  n_workers: 1\n"
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))

	ctr, err := vmanomaly.Run(ctx, testImage,
		vmanomaly.WithConfig(strings.NewReader("replaced: true\n")),
		vmanomaly.WithConfigFile(path),
		vmanomaly.WithAcceptEULA(),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.Equal(t, config, vmtest.ReadFile(t, ctr, configPath))

	code, out, err := ctr.Exec(ctx, []string{"stat", "-c", "%a", configPath}, tcexec.Multiplexed())
	require.NoError(t, err)
	require.Zero(t, code)

	mode, err := io.ReadAll(out)
	require.NoError(t, err)
	require.Equal(t, "644\n", string(mode))
}

func TestRun_esaNotAccepted(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{
			name: "no-option",
		},
		{
			name: "eula-false",
			opts: []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("--eula=false")},
		},
		{
			name: "empty-license",
			opts: []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("--license=")},
		},
		{
			name: "empty-license-file-env",
			opts: []testcontainers.ContainerCustomizer{testcontainers.WithEnv(map[string]string{"VM_LICENSE_FILE": ""})},
		},
		{
			// An explicit --licenseFile overrides VM_LICENSE_FILE.
			name: "empty-license-file-overrides-env",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithEnv(map[string]string{"VM_LICENSE_FILE": "/license"}),
				testcontainers.WithCmdArgs("--licenseFile="),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmanomaly.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmanomaly")
			require.ErrorContains(t, err, "https://victoriametrics.com/legal/esa/")
			require.ErrorContains(t, err, "WithAcceptEULA")
			require.Nil(t, ctr)
		})
	}
}

func TestRun_esaAccepted(t *testing.T) {
	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantCmd []string
	}{
		{
			name:    "with-accept-eula",
			opts:    []testcontainers.ContainerCustomizer{vmanomaly.WithAcceptEULA()},
			wantCmd: []string{"--eula"},
		},
		{
			name:    "eula-flag",
			opts:    []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("-eula=true")},
			wantCmd: []string{"-eula=true"},
		},
		{
			name:    "license",
			opts:    []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("--license=key")},
			wantCmd: []string{"--license=key"},
		},
		{
			name:    "license-file",
			opts:    []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("--licenseFile=/license")},
			wantCmd: []string{"--licenseFile=/license"},
		},
		{
			name:    "license-file-env",
			opts:    []testcontainers.ContainerCustomizer{testcontainers.WithEnv(map[string]string{"VM_LICENSE_FILE": "/license"})},
			wantCmd: nil,
		},
		{
			// Only --licenseFile overrides VM_LICENSE_FILE, not --license.
			name: "empty-license-with-license-file-env",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithEnv(map[string]string{"VM_LICENSE_FILE": "/license"}),
				testcontainers.WithCmdArgs("--license="),
			},
			wantCmd: []string{"--license="},
		},
		{
			// Flags follow the order of the options.
			name: "with-cmd-args",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithCmdArgs("--loggerLevel=WARNING"),
				vmanomaly.WithAcceptEULA(),
			},
			wantCmd: []string{"--loggerLevel=WARNING", "--eula"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.wantCmd, probeCmd(t, tt.opts...))
		})
	}
}

// probeCmd calls vmanomaly.Run with the given options and with a pre-create
// hook that captures the container command and fails, so that no container
// is created. The hook runs after the check of the ESA acceptance: the test
// fails if Run stops at that check.
func probeCmd(t *testing.T, opts ...testcontainers.ContainerCustomizer) []string {
	t.Helper()

	errProbe := errors.New("probe")

	var cmd []string
	opts = append(opts, testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PreCreates: []testcontainers.ContainerRequestHook{
			func(_ context.Context, req testcontainers.ContainerRequest) error {
				cmd = slices.Clone(req.Cmd)
				return errProbe
			},
		},
	}))

	ctr, err := vmanomaly.Run(context.Background(), testImage, opts...)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorIs(t, err, errProbe)
	require.Nil(t, ctr)

	return cmd
}

func TestRun_invalidOptions(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		{
			name:    "nil-config-reader",
			opts:    []testcontainers.ContainerCustomizer{vmanomaly.WithConfig(nil)},
			wantErr: "config reader must not be nil",
		},
		{
			name:    "empty-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmanomaly.WithConfigFile("")},
			wantErr: "config file path must not be empty",
		},
		{
			name:    "missing-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmanomaly.WithConfigFile("missing.yaml")},
			wantErr: "config file: stat missing.yaml",
		},
		{
			name:    "directory-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmanomaly.WithConfigFile(".")},
			wantErr: "is a directory",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run checks the options before the ESA acceptance, so the tests
			// do not need to accept it.
			ctr, err := vmanomaly.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmanomaly")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		{
			// A config without a reader section is invalid.
			name:    "invalid-config",
			opts:    []testcontainers.ContainerCustomizer{vmanomaly.WithConfig(strings.NewReader("settings:\n  n_workers: 1\n"))},
			wantErr: "container exited with code 1",
		},
		{
			name:    "invalid-flag",
			opts:    []testcontainers.ContainerCustomizer{vmanomaly.WithConfig(strings.NewReader("preset: ui\n")), testcontainers.WithCmdArgs("--loggerLevel=VERBOSE")},
			wantErr: "container exited with code 2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmanomaly.Run(ctx, testImage, append(tt.opts, vmanomaly.WithAcceptEULA())...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmanomaly")
			require.ErrorContains(t, err, tt.wantErr)
			require.NotNil(t, ctr)
		})
	}
}
