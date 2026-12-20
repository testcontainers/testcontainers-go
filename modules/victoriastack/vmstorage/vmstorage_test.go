package vmstorage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmstorage"
)

const testImage = "victoriametrics/vmstorage:v1.158.0-cluster"

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmstorage.Run(ctx, testImage)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))

	// Run sets no flag by default.
	require.Empty(t, vmtest.Flags(t, endpoint))

	// The node has no data yet: this only shows that vmstorage accepts the
	// flush request.
	require.NoError(t, ctr.ForceFlush(ctx))
}

func TestRun_invalidOption(t *testing.T) {
	// Run fails before it creates a container.
	ctr, err := vmstorage.Run(context.Background(), testImage, vmstorage.WithRetentionPeriod(""))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmstorage")
	require.ErrorContains(t, err, "retention period must not be empty")
	require.Nil(t, ctr)
}

func TestRun_startupFailure(t *testing.T) {
	// vmstorage exits at startup with a retention period below one day. Run
	// returns the container together with the error, so that the caller can
	// terminate it.
	ctr, err := vmstorage.Run(context.Background(), testImage, vmstorage.WithRetentionPeriod("1h"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmstorage")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}

func TestWithRetentionPeriod(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vmstorage.WithRetentionPeriod("2d")(&req))
	require.Equal(t, []string{"-retentionPeriod=2d"}, req.Cmd)
}

func TestWithDedupMinScrapeInterval(t *testing.T) {
	ctr, err := vmstorage.Run(context.Background(), testImage, vmstorage.WithDedupMinScrapeInterval(time.Minute))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.Equal(t, "1m0s", vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-dedup.minScrapeInterval"])
}
