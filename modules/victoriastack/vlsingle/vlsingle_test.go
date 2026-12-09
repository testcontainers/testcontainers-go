package vlsingle_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlsingle"
)

const testImage = "victoriametrics/victoria-logs:v1.55.0"

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vlsingle.Run(ctx, testImage)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	insertURL := vmtest.URL(t, ctr.JSONLineURL)
	require.Equal(t, endpoint+"/insert/jsonline", insertURL)

	// Run sets no flag by default.
	require.Empty(t, vmtest.Flags(t, endpoint))

	now := time.Now()
	vmtest.IngestLogs(t, insertURL, []vmtest.LogEntry{
		{Time: now.Add(-time.Second), Msg: "first", App: "tc-run"},
		{Time: now, Msg: "second", App: "tc-run"},
	})

	// On a single node one flush is enough: the query that follows it sees
	// all the logs.
	require.NoError(t, ctr.ForceFlush(ctx))
	require.Equal(t, 2, vmtest.LogsQLCount(t, endpoint, "app:=tc-run"))
}

func TestWithRetentionPeriod(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vlsingle.WithRetentionPeriod("2d")(&req))
	require.Equal(t, []string{"-retentionPeriod=2d"}, req.Cmd)
}

func TestRun_emptyRetentionPeriod(t *testing.T) {
	ctr, err := vlsingle.Run(context.Background(), testImage, vlsingle.WithRetentionPeriod(""))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vlsingle: ")
	require.ErrorContains(t, err, "retention period must not be empty")
	require.Nil(t, ctr)
}

func TestRun_startupFailure(t *testing.T) {
	// VictoriaLogs exits at startup with a retention period below one day.
	// Run returns the container together with the error, so that the caller
	// can terminate it.
	ctr, err := vlsingle.Run(context.Background(), testImage, vlsingle.WithRetentionPeriod("1h"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vlsingle: ")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}
