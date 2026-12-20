package vmagent_test

import (
	"context"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage         = "victoriametrics/vmagent:v1.158.0"
	testVMSingleImage = "victoriametrics/victoria-metrics:v1.158.0"

	// unreachableRemoteWriteURL is a remote write URL whose host does not
	// resolve. vmagent starts anyway, and buffers the data it receives.
	unreachableRemoteWriteURL = "http://vmsingle:8428/api/v1/write"
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmagent.Run(ctx, testImage, vmagent.WithRemoteWriteURL(unreachableRemoteWriteURL))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/ready"))

	require.Equal(t, endpoint+"/api/v1/write", vmtest.URL(t, ctr.RemoteWriteURL))

	// The module sets no flag of its own. vmagent hides the value of the
	// remote write URL on the /flags page.
	require.Equal(t, map[string]string{"-remoteWrite.url": "secret"}, vmtest.Flags(t, endpoint))

	// vmagent accepts data while the remote storage is unreachable.
	vmtest.ImportPrometheus(t, endpoint, "tc_buffered 1\n")
}

func TestRun_missingRemoteWriteURL(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "no-options"},
		{name: "empty-flag-value", opts: []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("-remoteWrite.url=")}},
		{name: "empty-flag-overrides-environment", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-envflag.enable", "-remoteWrite.url="),
			testcontainers.WithEnv(map[string]string{"remoteWrite_url": unreachableRemoteWriteURL}),
		}},
		// WithCmd replaces the flag set by the option passed before it.
		{name: "replaced-by-cmd", opts: []testcontainers.ContainerCustomizer{
			vmagent.WithRemoteWriteURL(unreachableRemoteWriteURL),
			testcontainers.WithCmd("-remoteWrite.label=env=test"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmagent.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "remote write URL is required: use WithRemoteWriteURL")
			require.ErrorContains(t, err, "run vmagent")
			require.Nil(t, ctr)
		})
	}
}

// TestRun_remoteWriteURLWithoutOption checks that Run accepts a remote write
// URL set without WithRemoteWriteURL, where vmagent reads it too: its /flags
// page lists the flag as set.
func TestRun_remoteWriteURLWithoutOption(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "flag", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-remoteWrite.url", unreachableRemoteWriteURL),
		}},
		{name: "environment-variable", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"remoteWrite_url": unreachableRemoteWriteURL}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
		{name: "config-modifier", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-envflag.enable"),
			testcontainers.WithConfigModifier(func(cfg *container.Config) {
				cfg.Env = append(cfg.Env, "remoteWrite_url="+unreachableRemoteWriteURL)
			}),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmagent.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, "secret", vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-remoteWrite.url"])
		})
	}
}

func TestRun_remoteWriteToVMSingle(t *testing.T) {
	ctx := context.Background()

	nw := vmtest.NewNetwork(t)

	// Two storages, to check that the data is sent to every remote write URL.
	aliases := []string{"vmsingle-0", "vmsingle-1"}
	storages := make([]*vmsingle.Container, 0, len(aliases))
	for _, alias := range aliases {
		vm, err := vmsingle.Run(ctx, testVMSingleImage, network.WithNetwork([]string{alias}, nw))
		testcontainers.CleanupContainer(t, vm)
		require.NoError(t, err)

		storages = append(storages, vm)
	}

	// The second URL and one of the labels have a comma, which the options
	// must keep: vmagent would split an unquoted value of an array flag there.
	ctr, err := vmagent.Run(ctx, testImage,
		network.WithNetwork([]string{"vmagent"}, nw),
		vmagent.WithRemoteWriteURL(
			"http://vmsingle-0:8428/api/v1/write",
			"http://vmsingle-1:8428/api/v1/write?extra_label=storage=second,one",
		),
		vmagent.WithRemoteWriteLabels(map[string]string{
			"env":  "test",
			"team": "a,b",
		}),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	vmtest.ImportPrometheus(t, vmtest.URL(t, ctr.HTTPEndpoint), "tc_vmagent_test{foo=\"bar\"} 42\n")

	wantLabels := []map[string]string{
		{"__name__": "tc_vmagent_test", "foo": "bar", "env": "test", "team": "a,b"},
		{"__name__": "tc_vmagent_test", "foo": "bar", "env": "test", "team": "a,b", "storage": "second,one"},
	}

	for i, vm := range storages {
		t.Run(aliases[i], func(t *testing.T) {
			endpoint := vmtest.URL(t, vm.HTTPEndpoint)

			vmtest.FlushUntil(t, vm, func(collect *assert.CollectT) {
				series := vmtest.Export(collect, endpoint, "tc_vmagent_test")
				require.Len(collect, series, 1)
				require.Equal(collect, wantLabels[i], series[0].Metric)
				require.Equal(collect, []float64{42}, series[0].Values)
			})
		})
	}
}

func TestWithScrapeConfigFile(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmagent.Run(ctx, testImage,
		vmagent.WithRemoteWriteURL(unreachableRemoteWriteURL),
		vmagent.WithScrapeConfigFile("testdata/scrape.yml"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "/etc/vmagent/scrape.yml", vmtest.Flags(t, endpoint)["-promscrape.config"])

	// vmagent scrapes the target of the file: itself.
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		var resp struct {
			Data struct {
				ActiveTargets []struct {
					Labels map[string]string `json:"labels"`
					Health string            `json:"health"`
				} `json:"activeTargets"`
			} `json:"data"`
		}
		vmtest.GetJSON(collect, endpoint+"/api/v1/targets", &resp)

		targets := resp.Data.ActiveTargets
		require.Len(collect, targets, 1)
		require.Equal(collect, "self", targets[0].Labels["job"])
		require.Equal(collect, "localhost:8429", targets[0].Labels["instance"])
		require.Equal(collect, "up", targets[0].Health)
	})
}

func TestWithDryRun(t *testing.T) {
	ctx := context.Background()

	t.Run("valid-config", func(t *testing.T) {
		// A dry run needs no remote write URL.
		ctr, err := vmagent.Run(ctx, testImage,
			vmagent.WithScrapeConfigFile("testdata/scrape.yml"),
			testcontainers.WithEntrypoint("/vmagent-prod", "-envflag.enable"),
			testcontainers.WithCmdArgs("-envflag.prefix=VM_"),
			testcontainers.WithEnv(map[string]string{"VM_dryRun": "true"}),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)

		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Equal(t, 0, state.ExitCode)
	})

	t.Run("templated-flag", func(t *testing.T) {
		ctr, err := vmagent.Run(ctx, testImage,
			testcontainers.WithCmdArgs("-dryRun=%{CHECK_ONLY}"),
			testcontainers.WithEnv(map[string]string{"CHECK_ONLY": "true"}),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		require.False(t, ctr.IsRunning())
	})

	t.Run("scrape-dry-run", func(t *testing.T) {
		ctr, err := vmagent.Run(ctx, testImage,
			vmagent.WithScrapeConfigFile("testdata/scrape.yml"),
			testcontainers.WithCmdArgs("-promscrape.config.dryRun"),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Zero(t, state.ExitCode)
	})

	t.Run("invalid-config", func(t *testing.T) {
		ctr, err := vmagent.Run(ctx, testImage,
			vmagent.WithScrapeConfig(strings.NewReader("scrape_configs:\n  - job_name: x\n    unknown_field: 1\n")),
			vmagent.WithDryRun(),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.ErrorContains(t, err, "run vmagent")
		require.ErrorContains(t, err, "dry run: configuration check failed with exit code")
		// The last log line of vmagent names the problem.
		require.ErrorContains(t, err, "unknown_field")
		require.NotNil(t, ctr)
	})
}

func TestRun_invalidOptions(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		opt     testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "no-remote-write-urls", opt: vmagent.WithRemoteWriteURL(), wantErr: "at least one remote write URL is required"},
		{name: "empty-remote-write-url", opt: vmagent.WithRemoteWriteURL(unreachableRemoteWriteURL, ""), wantErr: "remote write URL must not be empty"},
		{name: "empty-label-name", opt: vmagent.WithRemoteWriteLabels(map[string]string{"": "x"}), wantErr: `invalid label name ""`},
		{name: "label-name-with-equal-sign", opt: vmagent.WithRemoteWriteLabels(map[string]string{"a=b": "x"}), wantErr: `invalid label name "a=b"`},
		{name: "nil-scrape-config", opt: vmagent.WithScrapeConfig(nil), wantErr: "scrape config reader must not be nil"},
		{name: "empty-scrape-config-file", opt: vmagent.WithScrapeConfigFile(""), wantErr: "scrape config file path must not be empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmagent.Run(ctx, testImage, vmagent.WithRemoteWriteURL(unreachableRemoteWriteURL), tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, tt.wantErr)
			require.ErrorContains(t, err, "run vmagent")
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	ctx := context.Background()

	// vmagent exits at startup because of the unknown field of the scrape
	// configuration. Run returns the error of the wait strategy together
	// with the container, so that the caller can read its logs.
	ctr, err := vmagent.Run(ctx, testImage,
		vmagent.WithRemoteWriteURL(unreachableRemoteWriteURL),
		vmagent.WithScrapeConfig(strings.NewReader("unknown_field: true\n")),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmagent")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}
