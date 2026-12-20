package vmalert_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmalert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	recordingRules = `groups:
  - name: tc
    rules:
      - record: tc:const
        expr: vector(1)
`

	// logsQLRules has a LogsQL expression, which is not valid PromQL.
	logsQLRules = `groups:
  - name: tc-logs
    rules:
      - record: tc:logs_total
        expr: "* | stats count() as total"
`
)

// TestOptions checks, on the request, the flags that the tests with a
// container do not show.
func TestOptions(t *testing.T) {
	from := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.FixedZone("CET", 3600))

	tests := []struct {
		name    string
		opt     testcontainers.CustomizeRequestOption
		wantCmd []string
	}{
		{
			name:    "remote-read-url",
			opt:     vmalert.WithRemoteReadURL("http://vmsingle:8428"),
			wantCmd: []string{"-remoteRead.url=http://vmsingle:8428"},
		},
		{
			// A URL with a comma is quoted, so that vmalert does not split it.
			name:    "notifier-urls",
			opt:     vmalert.WithNotifierURL("http://alertmanager:9093", "http://alertmanager:9093/a,b"),
			wantCmd: []string{"-notifier.url=http://alertmanager:9093", `-notifier.url="http://alertmanager:9093/a,b"`},
		},
		{
			// The labels are sorted by name, and a value with a comma or a
			// quote is quoted.
			name: "external-labels",
			opt:  vmalert.WithExternalLabels(map[string]string{"env": "test", "cluster": "tc", "team": `a,"b"`}),
			wantCmd: []string{
				"-external.label=cluster=tc",
				"-external.label=env=test",
				`-external.label="team=a,\"b\""`,
			},
		},
		{
			// The explicit empty end clears any earlier bound.
			name:    "replay",
			opt:     vmalert.WithReplay(from, time.Time{}),
			wantCmd: []string{"-replay.timeFrom=2026-01-02T02:04:05Z", "-replay.timeTo="},
		},
		{
			name: "replay-with-end",
			opt:  vmalert.WithReplay(from.Add(time.Nanosecond), from.Add(2*time.Nanosecond)),
			wantCmd: []string{
				"-replay.timeFrom=2026-01-02T02:04:05.000000001Z",
				"-replay.timeTo=2026-01-02T02:04:05.000000002Z",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req testcontainers.GenericContainerRequest
			require.NoError(t, tt.opt(&req))
			require.Equal(t, tt.wantCmd, req.Cmd)
		})
	}
}

func TestWithNotifierURL(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmalert.Run(ctx, testImage,
		vmalert.WithDatasourceURL(vmsingleURL),
		vmalert.WithNotifierURL("http://alertmanager-1:9093", "http://%{AM_HOST}:9093"),
		testcontainers.WithEnv(map[string]string{"AM_HOST": "alertmanager-2"}),
		vmalert.WithRuleFiles("testdata/alerts.yaml"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	cmd := containerCmd(t, ctr)
	require.NotContains(t, cmd, "-notifier.blackhole")
	require.Contains(t, cmd, `-notifier.url="http://%{AM_HOST}:9093"`)
	require.Equal(t, []string{
		"http://alertmanager-1:9093/api/v2/alerts",
		"http://alertmanager-2:9093/api/v2/alerts",
	}, notifierAddresses(t, vmtest.URL(t, ctr.HTTPEndpoint)))
}

func TestWithRules(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmalert.Run(ctx, testImage,
		vmalert.WithDatasourceURL(vmsingleURL),
		// Recording rules need a remote write URL.
		vmalert.WithRemoteWriteURL(vmsingleURL),
		vmalert.WithEvaluationInterval(5*time.Second),
		// Preinstall a rule at a sparse index before adding module files.
		testcontainers.WithFiles(testcontainers.ContainerFile{
			Reader: strings.NewReader("groups: []"), ContainerFilePath: "/etc/vmalert/rules/rules-1.yml", FileMode: 0o644,
		}),
		vmalert.WithRuleFiles("testdata/rules.yml", "testdata/alerts.yaml"),
		testcontainers.WithCmdArgs("-notifier.blackhole"),
		vmalert.WithRules(strings.NewReader(recordingRules)),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	type group struct {
		file     string
		interval float64
	}

	groups := map[string]group{}
	for _, g := range getRules(t, vmtest.URL(t, ctr.HTTPEndpoint)).Data.Groups {
		groups[g.Name] = group{file: g.File, interval: g.Interval}
	}

	require.Equal(t, "groups: []", vmtest.ReadFile(t, ctr, "/etc/vmalert/rules/rules-1.yml"))

	// WithRuleFiles and WithRules number their files together, and a host
	// file keeps its ".yaml" extension. The interval of
	// WithEvaluationInterval applies to the group that does not set its own.
	require.Equal(t, map[string]group{
		"recording": {file: "/etc/vmalert/rules/rules-0.yml", interval: 1},
		"alerting":  {file: "/etc/vmalert/rules/rules-2.yaml", interval: 1},
		"tc":        {file: "/etc/vmalert/rules/rules-3.yml", interval: 5},
	}, groups)
}

func TestWithDryRun(t *testing.T) {
	ctx := context.Background()

	t.Run("valid-rules", func(t *testing.T) {
		ctr, err := vmalert.Run(ctx, testImage,
			vmalert.WithRules(strings.NewReader(recordingRules)),
			testcontainers.WithConfigModifier(func(cfg *container.Config) {
				cfg.Entrypoint = []string{"/vmalert-prod", "-dryRun"}
			}),
			// A dry run only validates rules, even with conflicting notifier flags.
			vmalert.WithNotifierURL("http://alertmanager:9093"),
			testcontainers.WithCmdArgs("-notifier.blackhole"),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.NoError(t, err)

		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Running)
		require.Zero(t, state.ExitCode)
	})

	t.Run("invalid-expression", func(t *testing.T) {
		rules := strings.ReplaceAll(recordingRules, "vector(1)", "vector(")

		ctr, err := vmalert.Run(ctx, testImage,
			vmalert.WithRules(strings.NewReader(rules)),
			vmalert.WithDryRun(),
		)
		testcontainers.CleanupContainer(t, ctr)
		require.ErrorContains(t, err, "run vmalert")
		require.ErrorContains(t, err, "dry run: configuration check failed with exit code")
		// The last log line names the rule.
		require.ErrorContains(t, err, `invalid expression for rule "tc:const"`)
		require.NotNil(t, ctr)
	})
}

func TestWithReplay(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	vm, err := vmsingle.Run(ctx, testVMSingleImage, network.WithNetwork([]string{"vmsingle"}, nw))
	testcontainers.CleanupContainer(t, vm)
	require.NoError(t, err)

	to := time.Now().Add(-time.Hour).Truncate(time.Minute)
	from := to.Add(-5 * time.Minute)

	ctr, err := vmalert.Run(ctx, testImage,
		network.WithNetwork([]string{"vmalert"}, nw),
		vmalert.WithDatasourceURL(vmsingleURL),
		vmalert.WithRemoteWriteURL(vmsingleURL),
		vmalert.WithRules(strings.NewReader(recordingRules)),
		vmalert.WithEvaluationInterval(time.Minute),
		vmalert.WithReplay(from, to),
		// Replay writes results to storage without initializing notifiers.
		testcontainers.WithCmdArgs("-notifier.blackhole", "-notifier.config=/unused.yml"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	// vmalert has exited once Run returns.
	require.False(t, ctr.IsRunning())
	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.False(t, state.Running)
	require.Zero(t, state.ExitCode)

	// One flush of the single-node storage makes the samples searchable.
	require.NoError(t, vm.ForceFlush(ctx))

	series := vmtest.Export(t, vmtest.URL(t, vm.HTTPEndpoint), "tc:const")
	require.Len(t, series, 1)
	require.NotEmpty(t, series[0].Timestamps)

	// The samples are within the replayed time range.
	for _, ts := range series[0].Timestamps {
		require.False(t, time.UnixMilli(ts).Before(from), "sample at %s before %s", time.UnixMilli(ts), from)
		require.False(t, time.UnixMilli(ts).After(to), "sample at %s after %s", time.UnixMilli(ts), to)
	}
}

func TestWithReplay_openEndClearsPreviousEnd(t *testing.T) {
	ctx := context.Background()
	from := time.Now().UTC().Add(-time.Hour)
	// With a stale end before the new start, vmalert would reject the range.
	ctr, err := vmalert.Run(ctx, testImage,
		vmalert.WithDatasourceURL(vmsingleURL),
		vmalert.WithRemoteWriteURL(vmsingleURL),
		vmalert.WithReplay(from.Add(-2*time.Hour), from.Add(-time.Hour)),
		vmalert.WithReplay(from, time.Time{}),
		testcontainers.WithWaitStrategy(wait.ForNop(wait.ForExit().WaitUntilReady)),
		testcontainers.WithNoStart(),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)
	require.False(t, ctr.IsRunning())
	require.NoError(t, ctr.Start(ctx))
	require.False(t, ctr.IsRunning())
}

func TestWithReplay_replacedCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// WithCmd leaves vmalert in server mode, so Run must wait for /health.
	ctr, err := vmalert.Run(ctx, testImage,
		vmalert.WithReplay(time.Now().Add(-time.Hour), time.Time{}),
		testcontainers.WithCmd("-datasource.url="+vmsingleURL),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)
	require.True(t, ctr.IsRunning())
	require.Equal(t, "OK", vmtest.Get(t, vmtest.URL(t, ctr.HTTPEndpoint)+"/health"))
}

func TestWithReplay_failure(t *testing.T) {
	ctx := context.Background()

	// The datasource does not resolve, so the evaluation of the rule fails.
	ctr, err := vmalert.Run(ctx, testImage,
		vmalert.WithDatasourceURL(vmsingleURL),
		vmalert.WithRemoteWriteURL(vmsingleURL),
		vmalert.WithRules(strings.NewReader(recordingRules)),
		vmalert.WithReplay(time.Now().Add(-2*time.Minute), time.Time{}),
		testcontainers.WithCmdArgs("-replay.ruleRetryAttempts=1"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmalert")
	require.ErrorContains(t, err, "replay: rules replay failed with exit code")
	// The last log line names the rule.
	require.ErrorContains(t, err, `rule "tc:const"`)
	require.NotNil(t, ctr)
}

func TestWithDefaultRuleType(t *testing.T) {
	ctx := context.Background()

	// vmalert loads the LogsQL rule, which it would reject as PromQL, and
	// reports the type of its group.
	ctr, err := vmalert.Run(ctx, testImage,
		vmalert.WithDatasourceURL("http://vlsingle:9428"),
		// Recording rules need a remote write URL.
		vmalert.WithRemoteWriteURL(vmsingleURL),
		vmalert.WithRules(strings.NewReader(logsQLRules)),
		vmalert.WithDefaultRuleType(vmalert.RuleTypeVLogs),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	groups := getRules(t, vmtest.URL(t, ctr.HTTPEndpoint)).Data.Groups
	require.Len(t, groups, 1)
	require.Equal(t, "vlogs", groups[0].Type)
}
