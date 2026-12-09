package vmsingle_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	testImage = "victoriametrics/victoria-metrics:v1.158.0"

	// scrapeConfig is the content of testdata/scrape.yml: VictoriaMetrics
	// scrapes itself.
	scrapeConfig = `scrape_configs:
  - job_name: self
    scrape_interval: 1s
    static_configs:
      - targets: ["localhost:8428"]
`

	// relabelConfig is the content of testdata/relabel.yml.
	relabelConfig = `- action: drop
  source_labels: [env]
  regex: dev
- target_label: relabeled
  replacement: "yes"
`
)

// sampleTimestamp returns a timestamp, in milliseconds, for a sample that a
// test reads back right after a flush. It is a few seconds in the past: a
// query or an export without a time argument uses the current time rounded
// down to the whole second, and so misses a sample timestamped later in that
// second.
func sampleTimestamp() int64 {
	return time.Now().Add(-5 * time.Second).UnixMilli()
}

func TestRun(t *testing.T) {
	ctr, err := vmsingle.Run(context.Background(), testImage)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))

	// Run sets no flag by default.
	require.Empty(t, vmtest.Flags(t, endpoint))

	remoteWriteURL := vmtest.URL(t, ctr.RemoteWriteURL)
	require.Equal(t, endpoint+"/api/v1/write", remoteWriteURL)

	// VictoriaMetrics answers 204 to a remote write request, here an empty
	// one. A path that it does not serve would get 400.
	status, body := vmtest.Do(t, http.MethodPost, remoteWriteURL)
	require.Equal(t, http.StatusNoContent, status, body)
}

func TestRun_invalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opt     testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "nil-scrape-config", opt: vmsingle.WithScrapeConfig(nil), wantErr: "scrape config reader must not be nil"},
		{name: "empty-scrape-config-file", opt: vmsingle.WithScrapeConfigFile(""), wantErr: "scrape config file path must not be empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run fails before it creates a container.
			ctr, err := vmsingle.Run(context.Background(), testImage, tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmsingle")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	// VictoriaMetrics exits at startup with a retention period below one day.
	// Run returns the container together with the error, so that the caller
	// can terminate it.
	ctr, err := vmsingle.Run(context.Background(), testImage, vmsingle.WithRetentionPeriod("1h"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmsingle")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}

func TestWithRetentionPeriod(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vmsingle.WithRetentionPeriod("2d")(&req))
	require.Equal(t, []string{"-retentionPeriod=2d"}, req.Cmd)
}

func TestWithLatencyOffset(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmsingle.Run(ctx, testImage, vmsingle.WithLatencyOffset(0))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "0s", vmtest.Flags(t, endpoint)["-search.latencyOffset"])

	vmtest.ImportPrometheus(t, endpoint, fmt.Sprintf("tc_latency_test 3 %d\n", sampleTimestamp()))
	require.NoError(t, ctr.ForceFlush(ctx))

	// A query without the latency_offset argument returns a sample that is 5
	// seconds old: with the default offset of 30s, it would not.
	samples := vmtest.Query(t, endpoint, "tc_latency_test")
	require.Len(t, samples, 1)
	require.Equal(t, "3", samples[0].Value)
}

func TestWithDedupMinScrapeInterval(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmsingle.Run(ctx, testImage, vmsingle.WithDedupMinScrapeInterval(time.Minute))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "1m0s", vmtest.Flags(t, endpoint)["-dedup.minScrapeInterval"])

	// Two samples of one series in the same one-minute interval: only the
	// last one is left.
	interval := time.Now().Add(-3 * time.Minute).Truncate(time.Minute)
	vmtest.ImportPrometheus(t, endpoint, fmt.Sprintf("tc_dedup_test 1 %d\ntc_dedup_test 2 %d\n",
		interval.Add(10*time.Second).UnixMilli(), interval.Add(20*time.Second).UnixMilli()))
	require.NoError(t, ctr.ForceFlush(ctx))

	series := vmtest.Export(t, endpoint, "tc_dedup_test")
	require.Len(t, series, 1)
	require.Equal(t, []float64{2}, series[0].Values)
}

func TestWithScrapeConfig(t *testing.T) {
	tests := []struct {
		name string
		opt  testcontainers.CustomizeRequestOption
	}{
		{name: "reader", opt: vmsingle.WithScrapeConfig(strings.NewReader(scrapeConfig))},
		{name: "file", opt: vmsingle.WithScrapeConfigFile("testdata/scrape.yml")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmsingle.Run(context.Background(), testImage, tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
			require.Equal(t, "/etc/victoriametrics/scrape.yml", vmtest.Flags(t, endpoint)["-promscrape.config"])

			// VictoriaMetrics scrapes itself every second.
			vmtest.FlushUntil(t, ctr, func(collect *assert.CollectT) {
				samples := vmtest.Query(collect, endpoint, `up{job="self"}`, vmtest.WithParam("latency_offset", "1ms"))
				require.Len(collect, samples, 1)
				require.Equal(collect, "localhost:8428", samples[0].Metric["instance"])
				require.Equal(collect, "1", samples[0].Value)
			})
		})
	}
}

func TestWithRelabelConfig(t *testing.T) {
	tests := []struct {
		name string
		opt  testcontainers.CustomizeRequestOption
	}{
		{name: "reader", opt: vmsingle.WithRelabelConfig(strings.NewReader(relabelConfig))},
		{name: "file", opt: vmsingle.WithRelabelConfigFile("testdata/relabel.yml")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()

			ctr, err := vmsingle.Run(ctx, testImage, tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
			require.Equal(t, "/etc/victoriametrics/relabel.yml", vmtest.Flags(t, endpoint)["-relabelConfig"])

			ts := sampleTimestamp()
			vmtest.ImportPrometheus(t, endpoint, fmt.Sprintf("tc_relabel_test{env=\"dev\"} 1 %d\ntc_relabel_test{env=\"prod\"} 2 %d\n", ts, ts))
			require.NoError(t, ctr.ForceFlush(ctx))

			// The rules drop the "dev" series and add a label to the other one.
			series := vmtest.Export(t, endpoint, "tc_relabel_test")
			require.Len(t, series, 1)
			require.Equal(t, map[string]string{"__name__": "tc_relabel_test", "env": "prod", "relabeled": "yes"}, series[0].Metric)
		})
	}
}

func TestWithDryRun(t *testing.T) {
	ctx := context.Background()

	t.Run("valid-config", func(t *testing.T) {
		ctr, err := vmsingle.Run(ctx, testImage,
			vmsingle.WithRelabelConfig(strings.NewReader(relabelConfig)),
			vmsingle.WithScrapeConfigFile("testdata/scrape.yml"),
			testcontainers.WithCmdArgs("-dryRun"),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)

		// Run returns once VictoriaMetrics has checked the files and exited.
		require.False(t, ctr.IsRunning())
		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Zero(t, state.ExitCode)
	})

	t.Run("custom-exit-wait", func(t *testing.T) {
		ctr, err := vmsingle.Run(ctx, testImage,
			vmsingle.WithDryRun(),
			testcontainers.WithWaitStrategy(wait.ForNop(wait.ForExit().WaitUntilReady)),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Zero(t, state.ExitCode)
		require.False(t, ctr.IsRunning())
	})

	t.Run("scrape-dry-run", func(t *testing.T) {
		ctr, err := vmsingle.Run(ctx, testImage,
			vmsingle.WithScrapeConfigFile("testdata/scrape.yml"),
			testcontainers.WithCmdArgs("-envflag.enable", "-dryRun=false"),
			testcontainers.WithEnv(map[string]string{"promscrape_config_dryRun": "true"}),
			testcontainers.WithNoStart(),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		require.False(t, ctr.IsRunning())
		require.NoError(t, ctr.Start(ctx))
		require.False(t, ctr.IsRunning())
		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Zero(t, state.ExitCode)
	})

	t.Run("invalid-config", func(t *testing.T) {
		ctr, err := vmsingle.Run(ctx, testImage,
			vmsingle.WithRelabelConfig(strings.NewReader("- action: bad_action\n")),
			vmsingle.WithDryRun(),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.ErrorContains(t, err, "run vmsingle")
		require.ErrorContains(t, err, "dry run: configuration check failed with exit code")
		// The error ends with the last log line of VictoriaMetrics, which
		// names the action that it does not know.
		require.ErrorContains(t, err, "bad_action")
		require.NotNil(t, ctr)
	})
}

func TestRun_reuseWithDifferentMode(t *testing.T) {
	for _, tt := range []struct {
		name        string
		first, next testcontainers.ContainerCustomizer
		running     bool
	}{
		{"reuse-server", testcontainers.WithCmdArgs("-dryRun=false"), vmsingle.WithDryRun(), true},
		{"reuse-dry-run", vmsingle.WithDryRun(), testcontainers.WithCmdArgs("-dryRun=false"), false},
		{"reuse-entrypoint-dry-run", testcontainers.WithEntrypoint("/victoria-metrics-prod", "-dryRun"), testcontainers.WithCmdArgs("-dryRun=false"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reuse := testcontainers.WithReuseByName(fmt.Sprintf("vmsingle-reuse-%d", time.Now().UnixNano()))
			first, err := vmsingle.Run(t.Context(), testImage, reuse, tt.first, vmsingle.WithScrapeConfigFile("testdata/scrape.yml"))
			testcontainers.CleanupContainer(t, first)
			require.NoError(t, err)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			reused, err := vmsingle.Run(ctx, testImage, reuse, tt.next)
			require.NoError(t, err)
			require.Equal(t, first.GetContainerID(), reused.GetContainerID())
			state, err := reused.State(ctx)
			require.NoError(t, err)
			require.Equal(t, tt.running, state.Running)
		})
	}
}

func TestWithDisableCache(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmsingle.Run(ctx, testImage, vmsingle.WithDisableCache())
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "true", vmtest.Flags(t, endpoint)["-search.disableCache"])

	// seriesCount returns the last value of a range query that counts the
	// series of the test. The time range of the query ends 10 minutes ago:
	// VictoriaMetrics caches the responses for the data that is older than 5
	// minutes (-search.cacheTimestampOffset).
	end := time.Now().Truncate(time.Minute).Add(-10 * time.Minute)
	seriesCount := func() string {
		series := vmtest.QueryRange(t, endpoint, "count(tc_cache_test)", end.Add(-50*time.Minute), end, time.Minute)
		require.Len(t, series, 1)
		require.NotEmpty(t, series[0].Values)

		return series[0].Values[len(series[0].Values)-1]
	}

	ts := end.Add(-20 * time.Minute).UnixMilli()
	vmtest.ImportPrometheus(t, endpoint, fmt.Sprintf("tc_cache_test{s=\"a\"} 1 %d\n", ts))
	require.NoError(t, ctr.ForceFlush(ctx))
	require.Equal(t, "1", seriesCount())

	// Without the option, the response cached by the first query hides the
	// second series for up to 5 seconds.
	vmtest.ImportPrometheus(t, endpoint, fmt.Sprintf("tc_cache_test{s=\"b\"} 1 %d\n", ts))
	require.NoError(t, ctr.ForceFlush(ctx))
	require.Equal(t, "2", seriesCount())
}

func TestWithVMAlertProxyURL(t *testing.T) {
	nw := vmtest.NewNetwork(t)
	vmtest.RunVMAlert(t, nw)

	ctr, err := vmsingle.Run(context.Background(), testImage,
		network.WithNetwork([]string{"vmsingle"}, nw),
		vmsingle.WithVMAlertProxyURL(vmtest.VMAlertURL),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	// VictoriaMetrics forwards the alerting API to vmalert.
	vmtest.RequireVMAlertProxied(t, vmtest.URL(t, ctr.HTTPEndpoint), "/api/v1/rules")
}
