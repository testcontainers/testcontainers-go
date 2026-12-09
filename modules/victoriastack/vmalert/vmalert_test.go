package vmalert_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmalert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage         = "victoriametrics/vmalert:v1.158.0"
	testVMSingleImage = "victoriametrics/victoria-metrics:v1.158.0"

	// vmsingleURL only resolves in the tests that start a vmsingle container
	// with the "vmsingle" network alias. In the other tests vmalert starts
	// all the same, and only logs errors when it evaluates rules.
	vmsingleURL = "http://vmsingle:8428"
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := vmalert.Run(ctx, testImage, vmalert.WithDatasourceURL(vmsingleURL), testcontainers.WithCmdArgs("--"))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))

	require.Equal(t, []string{"-datasource.url=" + vmsingleURL, "--"}, containerCmd(t, ctr))
	require.Empty(t, notifierAddresses(t, endpoint))

	// No rules are loaded.
	require.Empty(t, getRules(t, endpoint).Data.Groups)
}

func TestRun_reuseByName(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	name := fmt.Sprintf("vmalert-reuse-%d", time.Now().UnixNano())
	reuse := testcontainers.WithReuseByName(name)
	missing, err := vmalert.Run(ctx, testImage, reuse)
	testcontainers.CleanupContainer(t, missing)
	require.ErrorContains(t, err, "datasource URL is required")
	require.Nil(t, missing)

	first, err := vmalert.Run(ctx, testImage, reuse, vmalert.WithDatasourceURL(vmsingleURL))
	testcontainers.CleanupContainer(t, first)
	require.NoError(t, err)

	reused, err := vmalert.Run(ctx, testImage, reuse)
	require.NoError(t, err)
	require.Equal(t, first.GetContainerID(), reused.GetContainerID())

	// A new command has no effect on the existing server. Its health probe must still run.
	reused, err = vmalert.Run(ctx, testImage, reuse,
		vmalert.WithDryRun(), vmalert.WithRules(strings.NewReader(recordingRules)),
		testcontainers.WithConfigModifier(func(cfg *container.Config) { cfg.Hostname = "vmalert" }),
	)
	require.NoError(t, err)
	require.Equal(t, first.GetContainerID(), reused.GetContainerID())
	require.Equal(t, "OK", vmtest.Get(t, vmtest.URL(t, reused.HTTPEndpoint)+"/health"))
}

func TestRun_envflag(t *testing.T) {
	for _, tt := range []struct {
		name      string
		blackhole string
		args      []string
	}{
		{name: "notifier-url", args: []string{"-envflag.enable"}},
		{name: "override-blackhole", blackhole: "true", args: []string{"-envflag.enable", "-notifier.blackhole=false"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{
				"datasource_url": vmsingleURL,
				"notifier_url":   "http://alertmanager:9093",
			}
			if tt.blackhole != "" {
				env["notifier_blackhole"] = tt.blackhole
			}
			ctr, err := vmalert.Run(context.Background(), testImage, testcontainers.WithEnv(env), testcontainers.WithCmdArgs(tt.args...))
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, tt.args, containerCmd(t, ctr))
			require.Equal(t, []string{"http://alertmanager:9093/api/v2/alerts"}, notifierAddresses(t, vmtest.URL(t, ctr.HTTPEndpoint)))
		})
	}
}

func TestRun_recordingRulesWithoutRemoteWrite(t *testing.T) {
	ctx := context.Background()

	// vmalert refuses recording rules without -remoteWrite.url and exits: Run
	// returns the exited container together with the error.
	ctr, err := vmalert.Run(ctx, testImage,
		vmalert.WithDatasourceURL(vmsingleURL),
		vmalert.WithRuleFiles("testdata/rules.yml"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vmalert")
	require.ErrorContains(t, err, "container exited")
	require.ErrorContains(t, err, "config contains recording rules")
	require.NotNil(t, ctr)
}

func TestRun_withVMSingle(t *testing.T) {
	ctx := context.Background()
	nw := vmtest.NewNetwork(t)

	vm, err := vmsingle.Run(ctx, testVMSingleImage, network.WithNetwork([]string{"vmsingle"}, nw))
	testcontainers.CleanupContainer(t, vm)
	require.NoError(t, err)

	ctr, err := vmalert.Run(ctx, testImage,
		network.WithNetwork([]string{"vmalert"}, nw),
		vmalert.WithDatasourceURL("http://%{VM_HOST}:8428"),
		vmalert.WithRemoteWriteURL("%{VM_URL}"),
		// vmalert accepts the flag. It has no state to restore here.
		vmalert.WithRemoteReadURL("http://%{VM_HOST}:8428"),
		testcontainers.WithEnv(map[string]string{"VM_HOST": "vmsingle", "VM_URL": vmsingleURL}),
		vmalert.WithRuleFiles("testdata/rules.yml", "testdata/alerts.yaml"),
		testcontainers.WithCmdArgs("-notifier.blackhole"),
		// The value with a comma must reach vmalert as one label value.
		vmalert.WithExternalLabels(map[string]string{"env": "test", "team": "a,b"}),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	t.Run("alert", func(t *testing.T) {
		endpoint := vmtest.URL(t, ctr.HTTPEndpoint)

		vmtest.Eventually(t, func(collect *assert.CollectT) {
			var resp alertsResponse
			vmtest.GetJSON(collect, endpoint+"/api/v1/alerts", &resp)
			require.Len(collect, resp.Data.Alerts, 1)

			alert := resp.Data.Alerts[0]
			require.Equal(collect, "AlwaysFiring", alert.Name)
			require.Equal(collect, "firing", alert.State)
			require.Equal(collect, "test", alert.Labels["severity"])
			require.Equal(collect, "test", alert.Labels["env"])
			require.Equal(collect, "a,b", alert.Labels["team"])
			require.Equal(collect, "always firing with value 1", alert.Annotations["summary"])
		})
	})

	t.Run("remote-write", func(t *testing.T) {
		vmEndpoint := vmtest.URL(t, vm.HTTPEndpoint)

		// vmalert sends the samples in the background, so the flush and the
		// read are retried until both series are there.
		vmtest.FlushUntil(t, vm, func(collect *assert.CollectT) {
			byName := map[string]vmtest.ExportedSeries{}
			for _, s := range vmtest.Export(collect, vmEndpoint, `{__name__=~"tc:const|ALERTS"}`) {
				byName[s.Metric["__name__"]] = s
			}

			// The result of the recording rule, with the label of the rule
			// and the external labels.
			recorded := byName["tc:const"]
			require.Equal(collect, "vmalert", recorded.Metric["src"])
			require.Equal(collect, "test", recorded.Metric["env"])
			require.Equal(collect, "a,b", recorded.Metric["team"])
			require.NotEmpty(collect, recorded.Values)
			require.InDelta(collect, 42.0, recorded.Values[0], 0)

			// The state of the alert.
			alerts := byName["ALERTS"]
			require.Equal(collect, "AlwaysFiring", alerts.Metric["alertname"])
			require.Equal(collect, "firing", alerts.Metric["alertstate"])
			require.Equal(collect, "test", alerts.Metric["env"])
		})
	})
}

func TestRun_invalidOptions(t *testing.T) {
	ctx := context.Background()

	now := time.Now()

	const noDatasource = "datasource URL is required: use WithDatasourceURL"

	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		// The options.
		{name: "empty-datasource-url", opts: opts(vmalert.WithDatasourceURL("")), wantErr: "datasource URL must not be empty"},
		{name: "empty-remote-write-url", opts: opts(vmalert.WithRemoteWriteURL("")), wantErr: "remote write URL must not be empty"},
		{name: "empty-remote-read-url", opts: opts(vmalert.WithRemoteReadURL("")), wantErr: "remote read URL must not be empty"},
		{name: "no-notifier-urls", opts: opts(vmalert.WithNotifierURL()), wantErr: "at least one notifier URL is required"},
		{name: "empty-notifier-url", opts: opts(vmalert.WithNotifierURL("http://am:9093", "")), wantErr: "notifier URL[1] must not be empty"},
		{name: "datasource-without-scheme", opts: opts(vmalert.WithDatasourceURL("vmsingle:8428")), wantErr: "invalid datasource URL"},
		{name: "remote-write-without-scheme", opts: opts(vmalert.WithRemoteWriteURL("vmsingle:8428")), wantErr: "invalid remote write URL"},
		{name: "remote-read-without-scheme", opts: opts(vmalert.WithRemoteReadURL("vmsingle:8428")), wantErr: "invalid remote read URL"},
		{name: "invalid-second-notifier", opts: opts(vmalert.WithNotifierURL("http://am:9093", "am:9093")), wantErr: "invalid notifier URL[1]"},
		{name: "unterminated-placeholder", opts: opts(vmalert.WithDatasourceURL("http://%{VM_HOST")), wantErr: "invalid datasource URL"},
		{name: "nil-rules", opts: opts(vmalert.WithRules(nil)), wantErr: "rules reader must not be nil"},
		{name: "no-rule-files", opts: opts(vmalert.WithRuleFiles()), wantErr: "at least one rule file path is required"},
		{name: "empty-rule-file", opts: opts(vmalert.WithRuleFiles("")), wantErr: "rule file path must not be empty"},
		{name: "missing-rule-file", opts: opts(vmalert.WithRuleFiles("testdata/missing.yml")), wantErr: "rule file: stat testdata/missing.yml"},
		{name: "rule-file-is-directory", opts: opts(vmalert.WithRuleFiles("testdata")), wantErr: `rule file: "testdata" is a directory`},
		{name: "zero-evaluation-interval", opts: opts(vmalert.WithEvaluationInterval(0)), wantErr: "evaluation interval must be positive, got 0s"},
		{
			name:    "empty-external-label-name",
			opts:    opts(vmalert.WithExternalLabels(map[string]string{"": "x"})),
			wantErr: "external label name must not be empty",
		},
		{
			name:    "invalid-external-label-name",
			opts:    opts(vmalert.WithExternalLabels(map[string]string{"a=b": "x"})),
			wantErr: `invalid external label name "a=b": must not contain "="`,
		},
		{name: "empty-default-rule-type", opts: opts(vmalert.WithDefaultRuleType("")), wantErr: "default rule type must not be empty"},
		{name: "replay-zero-start", opts: opts(vmalert.WithReplay(time.Time{}, now)), wantErr: "replay: start time must not be zero"},
		{name: "replay-end-not-after-start", opts: opts(vmalert.WithReplay(now, now)), wantErr: "must be after start time"},

		// The checks of the final command.
		{name: "no-datasource", wantErr: noDatasource},
		{
			// WithCmd drops the flag of the option passed before it.
			name:    "datasource-replaced-by-cmd",
			opts:    opts(vmalert.WithDatasourceURL(vmsingleURL), testcontainers.WithCmd("-evaluationInterval=1s")),
			wantErr: noDatasource,
		},
		{
			// The last value of the flag wins.
			name:    "empty-last-datasource",
			opts:    opts(vmalert.WithDatasourceURL(vmsingleURL), testcontainers.WithCmdArgs("-datasource.url=")),
			wantErr: noDatasource,
		},
		{
			// A flag of the command wins over the environment variable.
			name: "empty-datasource-with-env",
			opts: opts(
				testcontainers.WithEnv(map[string]string{"datasource_url": vmsingleURL}),
				testcontainers.WithCmdArgs("-envflag.enable", "-datasource.url="),
			),
			wantErr: noDatasource,
		},
		{name: "dry-run-empty-rule", opts: opts(vmalert.WithDryRun(), testcontainers.WithCmdArgs("-rule=")), wantErr: "dry run requires at least one rule file"},
		{name: "dry-run-without-rules", opts: opts(vmalert.WithDryRun()), wantErr: "dry run requires at least one rule file"},
		{
			name:    "replay-without-remote-write",
			opts:    opts(vmalert.WithDatasourceURL(vmsingleURL), vmalert.WithReplay(now.Add(-time.Hour), now)),
			wantErr: "replay requires a remote write URL",
		},
		{
			name: "entrypoint-replay-without-remote-write",
			opts: opts(
				testcontainers.WithEntrypoint("/vmalert-prod", "-replay.timeFrom="+now.Add(-time.Hour).Format(time.RFC3339)),
				vmalert.WithDatasourceURL(vmsingleURL),
			),
			wantErr: "replay requires a remote write URL",
		},
		{
			name: "environment-blackhole-with-notifier-url",
			opts: opts(
				vmalert.WithDatasourceURL(vmsingleURL),
				testcontainers.WithCmdArgs("-envflag.enable", "-envflag.prefix=VM_"),
				testcontainers.WithEnv(map[string]string{"VM_notifier_blackhole": "true"}),
				vmalert.WithNotifierURL("http://alertmanager:9093"),
			),
			wantErr: "notifier blackhole cannot be combined with a notifier URL or config",
		},
		{
			name: "blackhole-with-notifier-url",
			opts: opts(
				vmalert.WithDatasourceURL(vmsingleURL),
				vmalert.WithNotifierURL("http://alertmanager:9093"),
				testcontainers.WithCmdArgs("-notifier.blackhole"),
			),
			wantErr: "notifier blackhole cannot be combined with a notifier URL or config",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vmalert.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vmalert")
			require.ErrorContains(t, err, tt.wantErr)
			// The error is returned before the container is created.
			require.Nil(t, ctr)
		})
	}
}

// opts returns its arguments as a slice.
func opts(o ...testcontainers.ContainerCustomizer) []testcontainers.ContainerCustomizer {
	return o
}

// containerCmd returns the command of the container.
func containerCmd(t *testing.T, ctr *vmalert.Container) []string {
	t.Helper()

	info, err := ctr.Inspect(context.Background())
	require.NoError(t, err)

	return info.Config.Cmd
}

// rulesResponse is the part of the "/api/v1/rules" response that the tests
// read.
type rulesResponse struct {
	Data struct {
		Groups []struct {
			Name string `json:"name"`
			File string `json:"file"`
			Type string `json:"type"`
			// Interval is the evaluation interval, in seconds.
			Interval float64 `json:"interval"`
		} `json:"groups"`
	} `json:"data"`
}

// alertsResponse is the part of the "/api/v1/alerts" response that the tests
// read.
type alertsResponse struct {
	Data struct {
		Alerts []struct {
			Name        string            `json:"name"`
			State       string            `json:"state"`
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
		} `json:"alerts"`
	} `json:"data"`
}

// getRules returns the rule groups that vmalert has loaded.
func getRules(t *testing.T, endpoint string) rulesResponse {
	t.Helper()

	var resp rulesResponse
	vmtest.GetJSON(t, endpoint+"/api/v1/rules", &resp)

	return resp
}

// notifierAddresses returns the addresses that vmalert sends the alerts to.
func notifierAddresses(t *testing.T, endpoint string) []string {
	t.Helper()

	var resp struct {
		Data struct {
			Notifiers []struct {
				Targets []struct {
					Address string `json:"address"`
				} `json:"targets"`
			} `json:"notifiers"`
		} `json:"data"`
	}
	vmtest.GetJSON(t, endpoint+"/api/v1/notifiers", &resp)

	var addresses []string
	for _, n := range resp.Data.Notifiers {
		for _, target := range n.Targets {
			addresses = append(addresses, target.Address)
		}
	}

	return addresses
}
