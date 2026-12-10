package vtagent_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtcluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage   = "victoriametrics/vtagent:v0.13.0"
	testVTImage = "victoriametrics/victoria-traces:v0.13.0"

	// unreachableRemoteWriteURL is a remote write URL whose host does not
	// resolve. vtagent starts anyway, and buffers the spans it receives.
	unreachableRemoteWriteURL = "http://vtsingle:10428/insert/opentelemetry/v1/traces"
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vtagent.Run(ctx, testImage, vtagent.WithRemoteWriteURL(unreachableRemoteWriteURL))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))

	tracesURL := vmtest.URL(t, ctr.OTLPTracesURL)
	require.Equal(t, endpoint+"/insert/opentelemetry/v1/traces", tracesURL)

	// The module sets no flag of its own. vtagent hides the value of the
	// remote write URL on the /flags page.
	require.Equal(t, map[string]string{"-remoteWrite.url": "secret"}, vmtest.Flags(t, endpoint))

	// vtagent accepts spans while the remote storage is unreachable.
	vmtest.IngestSpans(t, tracesURL, []vmtest.Span{
		{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID(), Service: "tc-buffered", Name: "op"},
	})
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
			vtagent.WithRemoteWriteURL(unreachableRemoteWriteURL),
			testcontainers.WithCmd("-loggerLevel=WARN"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vtagent.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "remote write URL is required: use WithRemoteWriteURL")
			require.ErrorContains(t, err, "run vtagent")
			require.Nil(t, ctr)
		})
	}
}

// TestRun_remoteWriteURLWithoutOption checks that Run accepts a remote write
// URL set without WithRemoteWriteURL, where vtagent reads it too: its /flags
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
			testcontainers.WithEntrypoint("/vtagent-prod", "-remoteWrite.url", unreachableRemoteWriteURL),
		}},
		{name: "environment-variable", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"remoteWrite_url": unreachableRemoteWriteURL}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vtagent.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, "secret", vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-remoteWrite.url"])
		})
	}
}

func TestRun_remoteWriteToVTSingle(t *testing.T) {
	ctx := context.Background()

	nw := vmtest.NewNetwork(t)

	// Two storages, to check that the spans are sent to every remote write
	// URL. The short index flush interval makes a trace available by its ID
	// within a few seconds.
	aliases := []string{"vtsingle-0", "vtsingle-1"}
	storages := make([]*vtsingle.Container, 0, len(aliases))
	for _, alias := range aliases {
		vt, err := vtsingle.Run(ctx, testVTImage,
			network.WithNetwork([]string{alias}, nw),
			vtsingle.WithIndexFlushInterval(time.Second),
		)
		testcontainers.CleanupContainer(t, vt)
		require.NoError(t, err)

		storages = append(storages, vt)
	}

	// The second URL has a comma, which the option must keep: vtagent would
	// split an unquoted value of an array flag there.
	ctr, err := vtagent.Run(ctx, testImage,
		network.WithNetwork([]string{"vtagent"}, nw),
		vtagent.WithRemoteWriteURL(
			"http://vtsingle-0:10428/insert/opentelemetry/v1/traces",
			"http://vtsingle-1:10428/insert/opentelemetry/v1/traces?extra_fields=storage=second,env=test",
		),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	traceID := vmtest.NewTraceID()
	want := []vmtest.JaegerSpan{
		{SpanID: vmtest.NewSpanID(), Operation: "GET /cart", Service: "tc-checkout"},
		{SpanID: vmtest.NewSpanID(), Operation: "SELECT cart", Service: "tc-checkout"},
	}
	vmtest.IngestSpans(t, vmtest.URL(t, ctr.OTLPTracesURL), []vmtest.Span{
		{TraceID: traceID, SpanID: want[0].SpanID, Service: "tc-checkout", Name: "GET /cart"},
		{TraceID: traceID, SpanID: want[1].SpanID, ParentSpanID: want[0].SpanID, Service: "tc-checkout", Name: "SELECT cart"},
	})

	// The whole second URL reached vtagent: the second storage takes the
	// extra fields from its query arguments.
	wantExtraFields := []map[string]string{
		{"storage": "", "env": ""},
		{"storage": "second", "env": "test"},
	}

	for i, vt := range storages {
		t.Run(aliases[i], func(t *testing.T) {
			endpoint := vmtest.URL(t, vt.HTTPEndpoint)

			vmtest.FlushUntil(t, vt, func(collect *assert.CollectT) {
				require.ElementsMatch(collect, want, vmtest.JaegerTrace(collect, endpoint, traceID))
			})

			// A LogsQL query does not see the newest spans unless the
			// latency offset is disabled. The "name" field keeps the spans
			// without extra fields in the result.
			rows := vmtest.LogsQL(t, endpoint, "trace_id:="+traceID+" | fields name, storage, env",
				vmtest.WithParam("disable_latency_offset", "1"))
			require.Len(t, rows, 2)

			for _, row := range rows {
				extraFields := map[string]string{"storage": row["storage"], "env": row["env"]}
				require.Equal(t, wantExtraFields[i], extraFields)
			}
		})
	}
}

func TestRun_remoteWriteTenant(t *testing.T) {
	ctx := context.Background()
	cluster, err := vtcluster.Run(ctx, testVTImage, vtcluster.WithLatencyOffset(0))
	t.Cleanup(func() { require.NoError(t, cluster.Terminate(context.Background())) })
	require.NoError(t, err)

	ctr, err := vtagent.Run(ctx, testImage,
		network.WithNetwork([]string{"vtagent"}, cluster.Network()),
		vtagent.WithRemoteWriteURL(cluster.InternalInsertEndpoint()+"/insert/opentelemetry/v1/traces"),
		testcontainers.WithCmdArgs("-remoteWrite.headers=AccountID:1^^ProjectID:2"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	clientTenant := vmtest.WithTenant(7, 9)
	span := vmtest.Span{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID(), Service: "checkout", Name: "pay"}
	vmtest.IngestSpans(t, vmtest.URL(t, ctr.OTLPTracesURL), []vmtest.Span{span}, clientTenant)

	endpoint := vmtest.URL(t, cluster.SelectEndpoint)
	query := "trace_id:=" + span.TraceID
	vmtest.FlushUntil(t, cluster, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, endpoint, query, vmtest.WithTenant(1, 2)))
	})
	require.Zero(t, vmtest.LogsQLCount(t, endpoint, query, clientTenant), "client tenant")
	require.Zero(t, vmtest.LogsQLCount(t, endpoint, query), "default tenant")
}

func TestRun_invalidOptions(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		opt     testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "no-remote-write-urls", opt: vtagent.WithRemoteWriteURL(), wantErr: "at least one remote write URL is required"},
		{name: "empty-remote-write-url", opt: vtagent.WithRemoteWriteURL(unreachableRemoteWriteURL, ""), wantErr: "remote write URL must not be empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vtagent.Run(ctx, testImage, vtagent.WithRemoteWriteURL(unreachableRemoteWriteURL), tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, tt.wantErr)
			require.ErrorContains(t, err, "run vtagent")
			require.Nil(t, ctr)
		})
	}
}

func TestRun_startupFailure(t *testing.T) {
	ctx := context.Background()

	// vtagent exits at startup because it does not support the scheme of the
	// URL. Run returns the error of the wait strategy together with the
	// container, so that the caller can read its logs.
	ctr, err := vtagent.Run(ctx, testImage, vtagent.WithRemoteWriteURL("ftp://vtsingle:10428/insert/opentelemetry/v1/traces"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vtagent")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)
}
