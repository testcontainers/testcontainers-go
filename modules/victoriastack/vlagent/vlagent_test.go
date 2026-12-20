package vlagent_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage         = "victoriametrics/vlagent:v1.55.0"
	testVLSingleImage = "victoriametrics/victoria-logs:v1.55.0"

	// unreachableRemoteWriteURL is a remote write URL whose host does not
	// resolve. vlagent starts anyway, and buffers the logs it receives.
	unreachableRemoteWriteURL = "http://vlsingle:9428/insert/native"
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vlagent.Run(ctx, testImage, vlagent.WithRemoteWriteURL(unreachableRemoteWriteURL))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))

	insertURL := vmtest.URL(t, ctr.JSONLineURL)
	require.Equal(t, endpoint+"/insert/jsonline", insertURL)

	// The module sets no flag of its own. vlagent hides the value of the
	// remote write URL on the /flags page.
	require.Equal(t, map[string]string{"-remoteWrite.url": "secret"}, vmtest.Flags(t, endpoint))

	// vlagent accepts logs while the remote storage is unreachable.
	vmtest.IngestLogs(t, insertURL, []vmtest.LogEntry{{Msg: "buffered", App: "tc-buffered"}})
}

func TestRun_missingRemoteWriteURL(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "no-options"},
		{name: "empty-flag-value", opts: []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("-remoteWrite.url=")}},
		// WithCmd replaces the flag set by the option passed before it.
		{name: "replaced-by-cmd", opts: []testcontainers.ContainerCustomizer{
			vlagent.WithRemoteWriteURL(unreachableRemoteWriteURL),
			testcontainers.WithCmd("-remoteWrite.format=jsonline"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vlagent.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "remote write URL is required: use WithRemoteWriteURL")
			require.ErrorContains(t, err, "run vlagent")
			require.Nil(t, ctr)
		})
	}
}

// TestRun_remoteWriteURLWithoutOption checks that Run accepts a remote write
// URL set without WithRemoteWriteURL, where vlagent reads it too: its /flags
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
		{name: "entrypoint", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEntrypoint("/vlagent-prod", "-remoteWrite.url", unreachableRemoteWriteURL),
		}},
		{name: "environment-variable", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"remoteWrite_url": unreachableRemoteWriteURL}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vlagent.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, "secret", vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-remoteWrite.url"])
		})
	}
}

func TestRun_remoteWriteToVLSingle(t *testing.T) {
	ctx := context.Background()

	nw := vmtest.NewNetwork(t)

	// Two storages, to check that the logs are sent to every remote write URL.
	aliases := []string{"vlsingle-0", "vlsingle-1"}
	storages := make([]*vlsingle.Container, 0, len(aliases))
	for _, alias := range aliases {
		vl, err := vlsingle.Run(ctx, testVLSingleImage, network.WithNetwork([]string{alias}, nw))
		testcontainers.CleanupContainer(t, vl)
		require.NoError(t, err)

		storages = append(storages, vl)
	}

	// The second URL has a comma, which the option must keep: vlagent would
	// split an unquoted value of an array flag there.
	ctr, err := vlagent.Run(ctx, testImage,
		network.WithNetwork([]string{"vlagent"}, nw),
		vlagent.WithRemoteWriteURL(
			"http://vlsingle-0:9428/insert/native",
			"http://vlsingle-1:9428/insert/jsonline?_stream_fields=app,level&extra_fields=via=jsonline",
		),
		// The formats apply to the URLs by position: the second URL gets JSON lines.
		testcontainers.WithCmdArgs("-remoteWrite.format=native", "-remoteWrite.format=jsonline"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	now := time.Now()
	vmtest.IngestLogs(t, vmtest.URL(t, ctr.JSONLineURL), []vmtest.LogEntry{
		{Time: now.Add(-time.Second), Msg: "first", App: "tc-vlagent", Level: "info"},
		{Time: now, Msg: "second", App: "tc-vlagent", Level: "error"},
	})

	tests := []struct {
		wantStreams []string
		wantVia     string
	}{
		// The native protocol keeps the log stream fields that vlagent got
		// with the logs.
		{wantStreams: []string{`{app="tc-vlagent"}`, `{app="tc-vlagent"}`}},
		// The whole second URL reached vlagent: the second storage takes the
		// stream fields and the extra field from its query arguments.
		{wantStreams: []string{`{app="tc-vlagent",level="info"}`, `{app="tc-vlagent",level="error"}`}, wantVia: "jsonline"},
	}

	for i, tt := range tests {
		t.Run(aliases[i], func(t *testing.T) {
			endpoint := vmtest.URL(t, storages[i].HTTPEndpoint)

			vmtest.FlushUntil(t, storages[i], func(collect *assert.CollectT) {
				rows := vmtest.LogsQL(collect, endpoint, "app:=tc-vlagent | sort by (_time)")
				require.Len(collect, rows, 2)

				for j, msg := range []string{"first", "second"} {
					require.Equal(collect, msg, rows[j]["_msg"])
					require.Equal(collect, tt.wantStreams[j], rows[j]["_stream"])
					require.Equal(collect, tt.wantVia, rows[j]["via"])
				}
			})
		})
	}
}

func TestRun_invalidOptions(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		opt     testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "no-remote-write-urls", opt: vlagent.WithRemoteWriteURL(), wantErr: "at least one remote write URL is required"},
		{name: "empty-remote-write-url", opt: vlagent.WithRemoteWriteURL(unreachableRemoteWriteURL, ""), wantErr: "remote write URL must not be empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vlagent.Run(ctx, testImage, vlagent.WithRemoteWriteURL(unreachableRemoteWriteURL), tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, tt.wantErr)
			require.ErrorContains(t, err, "run vlagent")
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	ctx := context.Background()

	// vlagent exits at startup because it does not support the scheme of the
	// URL. Run returns the error of the wait strategy together with the
	// container, so that the caller can read its logs.
	ctr, err := vlagent.Run(ctx, testImage, vlagent.WithRemoteWriteURL("ftp://vlsingle:9428/insert/native"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vlagent")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}
