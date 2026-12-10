package vmestimator_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmestimator"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage        = "victoriametrics/vmestimator:v0.1.19"
	testVMAgentImage = "victoriametrics/vmagent:v1.158.0"

	// configPath is where the module copies the streams config.
	configPath = "/etc/vmestimator/streams.yaml"

	metricNameStreams = `streams:
  - interval: 5m
  - interval: 5m
    group_by: ["__name__"]
`

	// The series of the test streams config on the metrics page: the total
	// number of series, and the number of metric names.
	globalEstimate = `cardinality_estimate{interval="5m0s",filter="",group_by_keys="__global__"}`
	namesEstimate  = `cardinality_estimate{interval="5m0s",filter="",group_by_keys="__group__",group_by_values="__name__"}`
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmestimator.Run(ctx, testImage, vmestimator.WithConfig(strings.NewReader(metricNameStreams)))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))
	require.Equal(t, endpoint+"/api/v1/write", vmtest.URL(t, ctr.RemoteWriteURL))
	require.Equal(t, endpoint+"/metrics", vmtest.URL(t, ctr.MetricsURL))

	require.Equal(t, map[string]string{
		"-config": configPath,
	}, vmtest.Flags(t, endpoint))
	require.Contains(t, vmtest.ReadFile(t, ctr, configPath), `group_by: ["__name__"]`)

	// Before any data arrives, each stream has one line with the value 0.
	require.Equal(t, map[string]float64{globalEstimate: 0, namesEstimate: 0}, estimates(t, endpoint+"/metrics"))
}

// Without a streams config or selector option, the command only contains the caller's flags.
func TestRun_flagOrder(t *testing.T) {
	cmd := probeCmd(t,
		testcontainers.WithCmdArgs("-deduplication.interval=2m"),
		vmestimator.WithDeduplicationInterval(time.Minute),
		testcontainers.WithCmdArgs("-loggerLevel=WARN"),
	)
	require.Equal(t, []string{
		"-deduplication.interval=2m",
		"-deduplication.interval=1m0s",
		"-loggerLevel=WARN",
	}, cmd)
}

// The configured streams estimate the total number of series and the
// number of series per metric name.
func TestRun_metricNameStreams(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	ctr, err := vmestimator.Run(ctx, testImage, network.WithNetwork([]string{"vmestimator"}, nw),
		vmestimator.WithConfig(strings.NewReader(metricNameStreams)),
		testcontainers.WithCmdArgs("-cardinalityMetrics.cacheTTL=0"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	agentEndpoint := runVMAgent(t, nw, "http://vmestimator:8490/api/v1/write")

	var sb strings.Builder
	for i := range 10 {
		fmt.Fprintf(&sb, "http_requests_total{path=\"/%d\"} 1\n", i)
	}
	for i := range 5 {
		fmt.Fprintf(&sb, "node_cpu{cpu=\"%d\"} 1\n", i)
	}
	vmtest.ImportPrometheus(t, agentEndpoint, sb.String())

	requireEstimates(t, vmtest.URL(t, ctr.MetricsURL), map[string]float64{
		globalEstimate:                      15,
		namesEstimate:                       2,
		nameEstimate("http_requests_total"): 10,
		nameEstimate("node_cpu"):            5,
	})
}

func TestWithConfig(t *testing.T) {
	const config = `streams:
  - interval: 10m
    group_by: ["job"]
    labels:
      source: tc
  - interval: 10m
    filter: '{job="api"}'
`

	tests := []struct {
		name string
		opt  testcontainers.ContainerCustomizer
		// wantConfig is a part of the config, to find in the file copied into
		// the container. want lists the series of the streams of the config.
		wantConfig string
		want       []string
	}{
		{
			name:       "reader",
			opt:        vmestimator.WithConfig(strings.NewReader(config)),
			wantConfig: "source: tc",
			want: []string{
				`cardinality_estimate{interval="10m0s",filter="",source="tc",group_by_keys="__group__",group_by_values="job"}`,
				`cardinality_estimate{interval="10m0s",filter="{job=\"api\"}",group_by_keys="__global__"}`,
			},
		},
		{
			name:       "file",
			opt:        vmestimator.WithConfigFile("testdata/streams.yaml"),
			wantConfig: "calculate_churn: true",
			want: []string{
				`cardinality_estimate{interval="15m0s",filter="",group_by_keys="__global__"}`,
				`cardinality_estimate{interval="15m0s",filter="",group_by_keys="__group__",group_by_values="job"}`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmestimator.Run(context.Background(), testImage, vmestimator.WithConfig(strings.NewReader("streams: []\n")), tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Contains(t, vmtest.ReadFile(t, ctr, configPath), tt.wantConfig)

			want := map[string]float64{}
			for _, series := range tt.want {
				want[series] = 0
			}
			require.Equal(t, want, estimates(t, vmtest.URL(t, ctr.MetricsURL)))
		})
	}
}

func TestWithConfig_reuse(t *testing.T) {
	const contents = "streams: []\n"
	config := vmestimator.WithConfig(strings.NewReader(contents))
	for range 2 {
		ctr, err := vmestimator.Run(context.Background(), testImage, config)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)
		require.Equal(t, contents, vmtest.ReadFile(t, ctr, configPath))
	}
}

func TestWithStorageNodes(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	aliases := []string{"vmestimator-storage-0", "vmestimator-storage-1"}
	selectorOpts := make([]testcontainers.ContainerCustomizer, 0, 2+len(aliases))
	selectorOpts = append(selectorOpts, network.WithNetwork([]string{"vmestimator-selector"}, nw),
		testcontainers.WithCmdArgs("-cardinalityMetrics.cacheTTL=0"),
	)
	remoteWriteURLs := make([]string, 0, len(aliases))
	storageMetricsURLs := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		storage, err := vmestimator.Run(ctx, testImage, network.WithNetwork([]string{alias}, nw),
			vmestimator.WithConfig(strings.NewReader(metricNameStreams)),
			testcontainers.WithCmdArgs("-cardinalityMetrics.cacheTTL=0"),
		)
		testcontainers.CleanupContainer(t, storage)
		require.NoError(t, err)

		// One WithStorageNodes call per storage node: the URLs accumulate.
		selectorOpts = append(selectorOpts, vmestimator.WithStorageNodes("http://"+alias+":8490"))
		remoteWriteURLs = append(remoteWriteURLs, "http://"+alias+":8490/api/v1/write")
		storageMetricsURLs = append(storageMetricsURLs, vmtest.URL(t, storage.MetricsURL))
	}

	selector, err := vmestimator.Run(ctx, testImage, selectorOpts...)
	testcontainers.CleanupContainer(t, selector)
	require.NoError(t, err)

	// A selector has no streams config.
	require.Equal(t, map[string]string{
		"-storageNode":                 "http://vmestimator-storage-0:8490,http://vmestimator-storage-1:8490",
		"-cardinalityMetrics.cacheTTL": "0s",
	}, vmtest.Flags(t, vmtest.URL(t, selector.HTTPEndpoint)))

	// vmagent replicates the same 12 series to both storage nodes.
	agentEndpoint := runVMAgent(t, nw, remoteWriteURLs...)

	var sb strings.Builder
	for i := range 12 {
		fmt.Fprintf(&sb, "queue_size{queue=\"q%d\"} 1\n", i)
	}
	vmtest.ImportPrometheus(t, agentEndpoint, sb.String())

	want := map[string]float64{
		globalEstimate:             12,
		namesEstimate:              1,
		nameEstimate("queue_size"): 12,
	}
	for _, metricsURL := range storageMetricsURLs {
		requireEstimates(t, metricsURL, want)
	}

	// The selector merges the estimates of the storage nodes: the series
	// written to both of them are counted once.
	requireEstimates(t, vmtest.URL(t, selector.MetricsURL), want)
}

func TestWithStorageNodes_flags(t *testing.T) {
	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
		want []string
	}{
		{
			name: "single-call",
			opts: []testcontainers.ContainerCustomizer{
				vmestimator.WithStorageNodes("http://vmestimator-storage-0:8490", "http://vmestimator-storage-1:8490"),
			},
			want: []string{
				"-storageNode=http://vmestimator-storage-0:8490",
				"-storageNode=http://vmestimator-storage-1:8490",
			},
		},
		{
			name: "multiple-calls",
			opts: []testcontainers.ContainerCustomizer{
				vmestimator.WithStorageNodes("http://vmestimator-storage-0:8490"),
				vmestimator.WithStorageNodes("http://vmestimator-storage-1:8490"),
			},
			want: []string{
				"-storageNode=http://vmestimator-storage-0:8490",
				"-storageNode=http://vmestimator-storage-1:8490",
			},
		},
		{
			// vmestimator splits the value of the flag on commas, unless the
			// value is quoted.
			name: "quoted",
			opts: []testcontainers.ContainerCustomizer{
				vmestimator.WithStorageNodes("http://vmestimator-storage-0:8490/?a=1,2"),
			},
			want: []string{
				`-storageNode="http://vmestimator-storage-0:8490/?a=1,2"`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, probeCmd(t, tt.opts...))
		})
	}
}

func TestRun_invalidConfig(t *testing.T) {
	ctx := context.Background()

	// vmestimator rejects unknown fields and exits at startup.
	ctr, err := vmestimator.Run(ctx, testImage,
		vmestimator.WithConfig(strings.NewReader("streams:\n  - unknown_field: true\n")),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmestimator")
	require.ErrorContains(t, err, "exited with code 255")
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
			name:    "nil-config-reader",
			opts:    []testcontainers.ContainerCustomizer{vmestimator.WithConfig(nil)},
			wantErr: "config reader must not be nil",
		},
		{
			name:    "empty-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmestimator.WithConfigFile("")},
			wantErr: "config file path must not be empty",
		},
		{
			name:    "missing-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmestimator.WithConfigFile("missing.yaml")},
			wantErr: "config file: stat missing.yaml",
		},
		{
			name:    "directory-config-file",
			opts:    []testcontainers.ContainerCustomizer{vmestimator.WithConfigFile(".")},
			wantErr: `config file: "." is a directory`,
		},
		{
			name:    "no-storage-nodes",
			opts:    []testcontainers.ContainerCustomizer{vmestimator.WithStorageNodes()},
			wantErr: "at least one storage node URL is required",
		},
		{
			name:    "empty-storage-node",
			opts:    []testcontainers.ContainerCustomizer{vmestimator.WithStorageNodes("http://vmestimator-storage-0:8490", "")},
			wantErr: `invalid storage node URL[1]: must be an absolute http or https URL`,
		},
		{
			name:    "storage-node-without-scheme",
			opts:    []testcontainers.ContainerCustomizer{vmestimator.WithStorageNodes("vmestimator-storage-0:8490")},
			wantErr: `invalid storage node URL[0]: must be an absolute http or https URL`,
		},
		{
			name: "config-and-storage-nodes",
			opts: []testcontainers.ContainerCustomizer{
				vmestimator.WithStorageNodes("http://vmestimator-storage-0:8490"),
				vmestimator.WithConfig(strings.NewReader("streams: []\n")),
			},
			wantErr: "WithConfig and WithConfigFile cannot be combined with WithStorageNodes",
		},
		{
			name: "config-file-and-storage-nodes",
			opts: []testcontainers.ContainerCustomizer{
				vmestimator.WithConfigFile("testdata/streams.yaml"),
				vmestimator.WithStorageNodes("http://vmestimator-storage-0:8490"),
			},
			wantErr: "WithConfig and WithConfigFile cannot be combined with WithStorageNodes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmestimator.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmestimator: "+tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

// probeCmd runs vmestimator.Run with the given options and a customizer that
// captures the container command and aborts before any container is created.
func probeCmd(t *testing.T, opts ...testcontainers.ContainerCustomizer) []string {
	t.Helper()

	errProbe := errors.New("probe")

	var cmd []string
	opts = append(opts, testcontainers.CustomizeRequestOption(func(req *testcontainers.GenericContainerRequest) error {
		cmd = slices.Clone(req.Cmd)
		return errProbe
	}))

	ctr, err := vmestimator.Run(context.Background(), testImage, opts...)
	require.ErrorIs(t, err, errProbe)
	require.Nil(t, ctr)

	return cmd
}

// runVMAgent starts a vmagent container on nw that forwards the data pushed
// to it to the given remote write URLs, and returns its HTTP endpoint.
func runVMAgent(t *testing.T, nw *testcontainers.DockerNetwork, remoteWriteURLs ...string) string {
	t.Helper()

	agent, err := vmagent.Run(context.Background(), testVMAgentImage,
		network.WithNetwork([]string{"vmagent"}, nw),
		vmagent.WithRemoteWriteURL(remoteWriteURLs...),
	)
	testcontainers.CleanupContainer(t, agent)
	require.NoError(t, err)

	return vmtest.URL(t, agent.HTTPEndpoint)
}

// nameEstimate returns the series of the test streams config that has the
// number of series of the given metric name.
func nameEstimate(name string) string {
	return fmt.Sprintf(`cardinality_estimate{interval="5m0s",filter="",group_by_keys="__name__",group_by_values="%[1]s",by__name__="%[1]s"}`, name)
}

// estimates returns the cardinality estimates of the metrics page at
// metricsURL, by series.
func estimates(t vmtest.TestingT, metricsURL string) map[string]float64 {
	t.Helper()

	return vmtest.MetricValues(vmtest.Get(t, metricsURL), "cardinality_estimate")
}

// requireEstimates waits until the metrics page at metricsURL has exactly
// the wanted cardinality estimates: vmagent forwards the data asynchronously,
// and vmestimator caches its metrics page for a second.
func requireEstimates(t *testing.T, metricsURL string, want map[string]float64) {
	t.Helper()

	vmtest.Eventually(t, func(collect *assert.CollectT) {
		require.Equal(collect, want, estimates(collect, metricsURL))
	})
}
