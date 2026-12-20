package vmestimator_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmestimator"
	"github.com/testcontainers/testcontainers-go/network"
)

func TestWithDeduplicationInterval(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	ctr, err := vmestimator.Run(ctx, testImage,
		network.WithNetwork([]string{"vmestimator"}, nw),
		vmestimator.WithConfig(strings.NewReader(metricNameStreams)),
		vmestimator.WithDeduplicationInterval(time.Minute),
		// Without a limit, the bloom filters of the deduplicator take up to
		// 3% of the memory of the Docker host.
		testcontainers.WithCmdArgs("-deduplication.maxSizeBytes=16MB", "-cardinalityMetrics.cacheTTL=0"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.Equal(t, "1m0s", vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-deduplication.interval"])

	agentEndpoint := runVMAgent(t, nw, "http://vmestimator:8490/api/v1/write")
	metricsURL := vmtest.URL(t, ctr.MetricsURL)

	// Every attempt writes the same series again. vmestimator passes a write
	// to the estimators if it has not seen the series since it last forgot
	// it, and drops the write otherwise. It forgets a series once per
	// deduplication interval, here a minute, so at most once in the 30
	// seconds that this loop can take: at most two writes pass, and the
	// third one, at the latest, is dropped.
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		vmtest.ImportPrometheus(collect, agentEndpoint, "tc_dedup 1\n")

		page := vmtest.Get(collect, metricsURL)
		require.Positive(collect, vmtest.MetricSum(page, "vmestimator_deduplication_dropped_total"))
		require.Equal(collect, 1.0, vmtest.MetricValues(page, "cardinality_estimate")[globalEstimate])
	})
}

func TestWithDeduplicationInterval_limits(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                                "-deduplication.interval=0s",
		30*time.Second + time.Nanosecond: "-deduplication.interval=30.000000001s",
		time.Minute:                      "-deduplication.interval=1m0s",
	} {
		t.Run(d.String(), func(t *testing.T) {
			cmd := probeCmd(t, vmestimator.WithDeduplicationInterval(d))
			require.Equal(t, []string{want}, cmd)
		})
	}

	for _, d := range []time.Duration{-time.Second, time.Nanosecond, 10 * time.Second, 30 * time.Second} {
		t.Run(d.String(), func(t *testing.T) {
			ctr, err := vmestimator.Run(context.Background(), testImage, vmestimator.WithDeduplicationInterval(d))
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmestimator: ")
			require.ErrorContains(t, err, "deduplication interval must be 0 or greater than 30s, got "+d.String())
			require.Nil(t, ctr)
		})
	}
}
