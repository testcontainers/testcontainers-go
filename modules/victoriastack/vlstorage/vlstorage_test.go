package vlstorage_test

import (
	"context"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlstorage"
)

const testImage = "victoriametrics/victoria-logs:v1.55.0"

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vlstorage.Run(ctx, testImage)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)

	// Run sets no flag by default.
	require.Empty(t, vmtest.Flags(t, endpoint))

	// The node serves the ingestion and querying APIs itself.
	now := time.Now()
	vmtest.IngestLogs(t, endpoint+"/insert/jsonline", []vmtest.LogEntry{
		{Time: now.Add(-time.Second), Msg: "first", App: "tc-run"},
		{Time: now, Msg: "second", App: "tc-run"},
	})

	// One flush is enough for the logs sent to the node directly: the query
	// that follows it sees all of them.
	require.NoError(t, ctr.ForceFlush(ctx))
	require.Equal(t, 2, vmtest.LogsQLCount(t, endpoint, "app:=tc-run"))
}

func TestWithRetentionPeriod(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vlstorage.WithRetentionPeriod("2d")(&req))
	require.Equal(t, []string{"-retentionPeriod=2d"}, req.Cmd)
}

func TestRun_storageNodeRejected(t *testing.T) {
	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "flag", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-storageNode=vlstorage-0:9428"),
		}},
		{name: "entrypoint", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEntrypoint("/victoria-logs-prod", "-storageNode=vlstorage-0:9428"),
		}},
		{name: "config-modifier", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithConfigModifier(func(cfg *container.Config) {
				cfg.Cmd = []string{"-storageNode=vlstorage-0:9428"}
			}),
		}},
		{name: "environment", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": "vlstorage-0:9428"}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run fails before it creates a container.
			ctr, err := vlstorage.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vlstorage: ")
			require.ErrorContains(t, err, "a storage node must not set -storageNode")
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	// VictoriaLogs exits at startup with a retention period below one day.
	// Run returns the container together with the error, so that the caller
	// can terminate it.
	ctr, err := vlstorage.Run(context.Background(), testImage, vlstorage.WithRetentionPeriod("1h"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vlstorage: ")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}
