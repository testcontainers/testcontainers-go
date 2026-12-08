package alertmanager_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/alertmanager"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

const (
	testImage = "prom/alertmanager:v0.35.1"

	// configPath is where the module copies the configuration file.
	configPath = "/etc/alertmanager/alertmanager.yml"

	// customConfig routes every alert to a receiver without integrations.
	customConfig = `route:
  receiver: tc-receiver
receivers:
  - name: tc-receiver
`
)

func TestRun(t *testing.T) {
	ctx := context.Background()

	ctr, err := alertmanager.Run(ctx, testImage)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/-/healthy"))

	require.Equal(t, []string{"--config.file=" + configPath, "--storage.path=/alertmanager"}, containerCmd(t, ctr))
	st := getStatus(t, endpoint)
	require.Contains(t, st.Config.Original, "web.hook")
	require.NotEqual(t, "disabled", st.Cluster.Status)

	alerts, err := ctr.Alerts(ctx)
	require.NoError(t, err)
	require.Empty(t, alerts)
}

func TestRun_cmdArgs(t *testing.T) {
	ctx := context.Background()

	ctr, err := alertmanager.Run(ctx, testImage, testcontainers.WithCmdArgs("--config.file="+configPath, "--cluster.listen-address="))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.Equal(t, []string{"--config.file=" + configPath, "--cluster.listen-address="}, containerCmd(t, ctr))
	require.Equal(t, "disabled", getStatus(t, vmtest.URL(t, ctr.HTTPEndpoint)).Cluster.Status)
}

func TestRun_cmd(t *testing.T) {
	ctx := context.Background()

	// WithCmd replaces the earlier retention flag. An explicit prefix overrides the external URL path.
	ctr, err := alertmanager.Run(ctx, testImage,
		alertmanager.WithDataRetention(time.Hour),
		testcontainers.WithFiles(testcontainers.ContainerFile{HostFilePath: "testdata/alertmanager.yml", ContainerFilePath: "/tmp/am.yml", FileMode: 0o644}),
		testcontainers.WithCmd("--config.file", "/tmp/am.yml", "--web.route-prefix", "/internal/"),
		alertmanager.WithExternalURL("http://alertmanager.example.com/am"),
		testcontainers.WithConfigModifier(func(cfg *container.Config) {
			cfg.Cmd = append(cfg.Cmd, "--storage.path=/tmp/alertmanager")
		}),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.Equal(t, []string{
		"--config.file", "/tmp/am.yml",
		"--web.route-prefix", "/internal/",
		"--web.external-url=http://alertmanager.example.com/am",
		"--storage.path=/tmp/alertmanager",
	}, containerCmd(t, ctr))
	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.True(t, strings.HasSuffix(endpoint, "/internal"))
	_, err = ctr.Alerts(ctx)
	require.NoError(t, err)
}

func TestRun_entrypointStoragePath(t *testing.T) {
	ctr, err := alertmanager.Run(context.Background(), testImage,
		testcontainers.WithEntrypoint("/bin/alertmanager", "--storage.path=/alertmanager"),
		testcontainers.WithCmd("--config.file="+configPath),
		alertmanager.WithDataRetention(time.Hour),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)
	require.Equal(t, []string{"--config.file=" + configPath, "--data.retention=1h0m0s"}, containerCmd(t, ctr))
}

func TestRun_repeatedFlag(t *testing.T) {
	ctx := context.Background()

	// A raw command can still pass a repeated flag to Alertmanager.
	ctr, err := alertmanager.Run(ctx, testImage,
		alertmanager.WithDataRetention(time.Hour),
		testcontainers.WithCmdArgs("--data.retention=2h"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run alertmanager")
	require.ErrorContains(t, err, "flag 'data.retention' cannot be repeated")
}

func TestRun_configFileFlag(t *testing.T) {
	ctx := context.Background()

	// A configuration option can be combined with a --config.file flag that
	// names the path to which the module copies the configuration.
	ctr, err := alertmanager.Run(ctx, testImage,
		alertmanager.WithConfig(strings.NewReader(customConfig)),
		testcontainers.WithCmdArgs("--config.file="+configPath),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.ElementsMatch(t, []string{"--config.file=" + configPath, "--storage.path=/alertmanager"}, containerCmd(t, ctr))

	require.Contains(t, getStatus(t, vmtest.URL(t, ctr.HTTPEndpoint)).Config.Original, "receiver: tc-receiver")
}

func TestRun_invalidConfig(t *testing.T) {
	ctx := context.Background()

	ctr, err := alertmanager.Run(ctx, testImage, alertmanager.WithConfig(strings.NewReader(`route:
  receiver: missing
receivers:
  - name: default
`)))
	testcontainers.CleanupContainer(t, ctr)

	// Alertmanager exits on startup: the error of Run ends with its last log
	// line, a logfmt record in which the quotes of the message are escaped.
	require.ErrorContains(t, err, "run alertmanager")
	require.ErrorContains(t, err, "container exited")
	require.ErrorContains(t, err, `undefined receiver \"missing\" used in route`)
	require.NotNil(t, ctr)
}

func TestRun_invalidOptions(t *testing.T) {
	ctx := context.Background()

	const otherConfigFile = "--config.file=/tmp/am.yml overrides the configuration of WithConfig, WithConfigFile or WithWebhookURL, " +
		"which is copied to /etc/alertmanager/alertmanager.yml"

	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		// The configuration options.
		{name: "nil-config", opts: opts(alertmanager.WithConfig(nil)), wantErr: "config reader must not be nil"},
		{name: "empty-config-file", opts: opts(alertmanager.WithConfigFile("")), wantErr: "config file path must not be empty"},
		{
			name:    "missing-config-file",
			opts:    opts(alertmanager.WithConfigFile("testdata/missing.yml")),
			wantErr: "config file: stat testdata/missing.yml",
		},
		{
			name:    "config-file-is-directory",
			opts:    opts(alertmanager.WithConfigFile("testdata")),
			wantErr: `config file: "testdata" is a directory`,
		},
		{name: "empty-webhook-url", opts: opts(alertmanager.WithWebhookURL("")), wantErr: "invalid webhook URL: must be an absolute http or https URL"},
		{
			name:    "webhook-url-without-scheme",
			opts:    opts(alertmanager.WithWebhookURL("receiver:8080/hook")),
			wantErr: `invalid webhook URL: must be an absolute http or https URL`,
		},
		{
			name:    "webhook-url-invalid-port",
			opts:    opts(alertmanager.WithWebhookURL("https://alice:pass@receiver:bad/hooks/demo?key=sample")),
			wantErr: `invalid webhook URL: must be an absolute http or https URL`,
		},
		// The options that set a flag.
		{name: "empty-external-url", opts: opts(alertmanager.WithExternalURL("")), wantErr: "invalid external URL: must be an absolute http or https URL"},
		{
			name:    "relative-external-url",
			opts:    opts(alertmanager.WithExternalURL("/am")),
			wantErr: `invalid external URL: must be an absolute http or https URL`,
		},
		{
			name:    "external-url-with-other-scheme",
			opts:    opts(alertmanager.WithExternalURL("ftp://am.example.com")),
			wantErr: `invalid external URL: must be an absolute http or https URL`,
		},
		{name: "zero-data-retention", opts: opts(alertmanager.WithDataRetention(0)), wantErr: "data retention must be positive, got 0s"},
		{
			name:    "negative-data-retention",
			opts:    opts(alertmanager.WithDataRetention(-time.Hour)),
			wantErr: "data retention must be positive, got -1h0m0s",
		},

		// The checks of the final command: a configuration option together
		// with another configuration file.
		{
			name: "config-file-flag-with-config",
			opts: opts(
				alertmanager.WithConfig(strings.NewReader(customConfig)),
				testcontainers.WithCmdArgs("--config.file=/tmp/am.yml"),
			),
			wantErr: otherConfigFile,
		},
		{
			name: "config-file-flag-as-two-arguments-with-config-file",
			opts: opts(
				alertmanager.WithConfigFile("testdata/alertmanager.yml"),
				testcontainers.WithCmd("--config.file", "/tmp/am.yml"),
			),
			wantErr: otherConfigFile,
		},
		{
			name: "config-file-flag-with-webhook-url",
			opts: opts(
				alertmanager.WithWebhookURL("http://receiver:8080/hook"),
				testcontainers.WithCmdArgs("--config.file=/tmp/am.yml"),
			),
			wantErr: otherConfigFile,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := alertmanager.Run(ctx, testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run alertmanager")
			require.ErrorContains(t, err, tt.wantErr)
			// The error is returned before the container is created.
			require.Nil(t, ctr)
		})
	}
}

type alertEndpoint struct {
	testcontainers.Container
	url string
}

func (e alertEndpoint) PortEndpoint(context.Context, string, string) (string, error) {
	return e.url, nil
}

func (e alertEndpoint) Inspect(context.Context) (*container.InspectResponse, error) {
	return &container.InspectResponse{}, nil
}

func TestAlertsReportsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.RedirectHandler("/elsewhere", http.StatusFound))
	t.Cleanup(srv.Close)
	ctr := &alertmanager.Container{Container: alertEndpoint{url: srv.URL}}

	_, err := ctr.Alerts(t.Context())
	require.ErrorContains(t, err, "unexpected status code 302")
}

func TestAlerts(t *testing.T) {
	ctx := context.Background()

	// A critical alert inhibits the warning alerts with the same name.
	ctr, err := alertmanager.Run(ctx, testImage, alertmanager.WithConfig(strings.NewReader(customConfig+`inhibit_rules:
  - source_matchers: [severity="critical"]
    target_matchers: [severity="warning"]
    equal: [alertname]
`)))
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)

	// alertsBySeverity returns the alerts by the value of their severity
	// label.
	alertsBySeverity := func(collect *assert.CollectT) map[string]alertmanager.Alert {
		alerts, err := ctr.Alerts(ctx)
		require.NoError(collect, err)

		bySeverity := map[string]alertmanager.Alert{}
		for _, a := range alerts {
			bySeverity[a.Labels["severity"]] = a
		}

		return bySeverity
	}

	postAlerts(t, endpoint, `[{
		"labels": {"alertname": "TCAlert", "severity": "warning"},
		"annotations": {"summary": "test alert"},
		"generatorURL": "http://vmalert:8880/rule"
	}]`)

	vmtest.Eventually(t, func(collect *assert.CollectT) {
		alerts := alertsBySeverity(collect)
		require.Len(collect, alerts, 1)

		a := alerts["warning"]
		require.Equal(collect, map[string]string{"alertname": "TCAlert", "severity": "warning"}, a.Labels)
		require.Equal(collect, map[string]string{"summary": "test alert"}, a.Annotations)
		require.Equal(collect, "http://vmalert:8880/rule", a.GeneratorURL)
		require.NotEmpty(collect, a.Fingerprint)
		require.Equal(collect, alertmanager.AlertStateActive, a.Status.State)
		require.Empty(collect, a.Status.SilencedBy)
		require.Empty(collect, a.Status.InhibitedBy)
		require.Equal(collect, []alertmanager.Receiver{{Name: "tc-receiver"}}, a.Receivers)
		require.False(collect, a.StartsAt.IsZero())
		require.True(collect, a.EndsAt.After(a.StartsAt))
		require.False(collect, a.UpdatedAt.IsZero())
	})

	// The critical alert inhibits the warning one.
	postAlerts(t, endpoint, `[{"labels": {"alertname": "TCAlert", "severity": "critical"}}]`)

	vmtest.Eventually(t, func(collect *assert.CollectT) {
		alerts := alertsBySeverity(collect)
		require.Len(collect, alerts, 2)

		require.Equal(collect, alertmanager.AlertStateActive, alerts["critical"].Status.State)
		require.Equal(collect, alertmanager.AlertStateSuppressed, alerts["warning"].Status.State)
		require.Equal(collect, []string{alerts["critical"].Fingerprint}, alerts["warning"].Status.InhibitedBy)
	})

	// A silence suppresses the critical alert.
	now := time.Now().UTC()
	silence, err := json.Marshal(map[string]any{
		"matchers":  []map[string]any{{"name": "severity", "value": "critical", "isRegex": false, "isEqual": true}},
		"startsAt":  now.Format(time.RFC3339),
		"endsAt":    now.Add(time.Hour).Format(time.RFC3339),
		"createdBy": "test",
		"comment":   "test",
	})
	require.NoError(t, err)

	status, body := vmtest.Do(t, http.MethodPost, endpoint+"/api/v2/silences", vmtest.WithBody("application/json", string(silence)))
	require.Equal(t, http.StatusOK, status, body)

	var created struct {
		SilenceID string `json:"silenceID"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	require.NotEmpty(t, created.SilenceID)

	vmtest.Eventually(t, func(collect *assert.CollectT) {
		critical := alertsBySeverity(collect)["critical"]
		require.Equal(collect, alertmanager.AlertStateSuppressed, critical.Status.State)
		require.Equal(collect, []string{created.SilenceID}, critical.Status.SilencedBy)
	})

	// A container using the bundled config must find the same silence on the volume.
	require.NoError(t, ctr.Stop(ctx, nil))
	restored, err := alertmanager.Run(ctx, testImage, testcontainers.WithHostConfigModifier(func(cfg *container.HostConfig) {
		cfg.VolumesFrom = []string{ctr.GetContainerID()}
	}))
	testcontainers.CleanupContainer(t, restored)
	require.NoError(t, err)
	var saved struct{ ID string }
	vmtest.GetJSON(t, vmtest.URL(t, restored.HTTPEndpoint)+"/api/v2/silence/"+created.SilenceID, &saved)
	require.Equal(t, created.SilenceID, saved.ID)
}

// opts returns its arguments as a slice.
func opts(o ...testcontainers.ContainerCustomizer) []testcontainers.ContainerCustomizer {
	return o
}

// statusResponse is the part of the "/api/v2/status" response that the tests
// read.
type statusResponse struct {
	Cluster struct {
		Status string `json:"status"`
	} `json:"cluster"`
	Config struct {
		Original string `json:"original"`
	} `json:"config"`
}

// getStatus returns the status of Alertmanager: the configuration that it
// has loaded and the state of the clustering.
func getStatus(t *testing.T, endpoint string) statusResponse {
	t.Helper()

	var resp statusResponse
	vmtest.GetJSON(t, endpoint+"/api/v2/status", &resp)

	return resp
}

// postAlerts pushes the alerts, a JSON array, to Alertmanager.
func postAlerts(t *testing.T, endpoint, alerts string) {
	t.Helper()

	status, body := vmtest.Do(t, http.MethodPost, endpoint+"/api/v2/alerts", vmtest.WithBody("application/json", alerts))
	require.Equal(t, http.StatusOK, status, body)
}

// containerCmd returns the command of the container.
func containerCmd(t *testing.T, ctr *alertmanager.Container) []string {
	t.Helper()

	info, err := ctr.Inspect(context.Background())
	require.NoError(t, err)

	return info.Config.Cmd
}
