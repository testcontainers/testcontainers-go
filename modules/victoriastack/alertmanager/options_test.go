package alertmanager_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/alertmanager"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

func TestWithConfig(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name         string
		opt          testcontainers.ContainerCustomizer
		wantReceiver string
	}{
		{name: "reader", opt: alertmanager.WithConfig(strings.NewReader(customConfig)), wantReceiver: "tc-receiver"},
		{name: "file", opt: alertmanager.WithConfigFile("testdata/alertmanager.yml"), wantReceiver: "file-receiver"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := alertmanager.Run(ctx, testImage, alertmanager.WithWebhookURL("http://unused:9093"), tt.opt)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			// Alertmanager routes an alert to the receiver of the
			// configuration.
			postAlerts(t, vmtest.URL(t, ctr.HTTPEndpoint), `[{"labels":{"alertname":"TCConfig"}}]`)

			vmtest.Eventually(t, func(collect *assert.CollectT) {
				alerts, err := ctr.Alerts(ctx)
				require.NoError(collect, err)
				require.Len(collect, alerts, 1)
				require.Equal(collect, []alertmanager.Receiver{{Name: tt.wantReceiver}}, alerts[0].Receivers)
			})
		})
	}
}

func TestWithWebhookURL(t *testing.T) {
	ctx := context.Background()

	type notification struct {
		Receiver string `json:"receiver"`
		Alerts   []struct {
			Status      string            `json:"status"`
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
		} `json:"alerts"`
	}
	notifications := make(chan notification, 1)
	port, hookURL := vmtest.HostServer(t, func(w http.ResponseWriter, req *http.Request) {
		var msg notification
		if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case notifications <- msg:
		default:
		}
	})

	ctr, err := alertmanager.Run(ctx, testImage,
		testcontainers.WithHostPortAccess(port),
		alertmanager.WithConfigFile("testdata/alertmanager.yml"),
		alertmanager.WithWebhookURL("http://unused:9093"),
		alertmanager.WithWebhookURL(hookURL),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.JSONEq(t, `{
		"route": {"receiver": "webhook"},
		"receivers": [{"name": "webhook", "webhook_configs": [{"url": "`+hookURL+`"}]}]
	}`, vmtest.ReadFile(t, ctr, configPath))

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)

	// An alert older than the initial group wait is delivered immediately.
	old := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	postAlerts(t, endpoint, `[{"labels":{"alertname":"TCWebhook","severity":"info"},"annotations":{"summary":"webhook test"},"startsAt":"`+old+`"}]`)

	var firing notification
	select {
	case firing = <-notifications:
	case <-time.After(time.Minute):
		t.Fatal("timed out waiting for the webhook")
	}
	require.Equal(t, alertmanager.WebhookReceiver, firing.Receiver)
	require.Len(t, firing.Alerts, 1)
	require.Equal(t, "firing", firing.Alerts[0].Status)
	require.Equal(t, map[string]string{"alertname": "TCWebhook", "severity": "info"}, firing.Alerts[0].Labels)
	require.Equal(t, "webhook test", firing.Alerts[0].Annotations["summary"])
}

func TestWithExternalURL(t *testing.T) {
	ctx := context.Background()

	const externalURL = "http://alertmanager.example.com/am"
	ctr, err := alertmanager.Run(ctx, testImage,
		alertmanager.WithExternalURL("http://earlier.example/other"),
		alertmanager.WithExternalURL(externalURL),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	require.ElementsMatch(t, []string{"--config.file=" + configPath, "--storage.path=/alertmanager", "--web.external-url=" + externalURL}, containerCmd(t, ctr))
	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.True(t, strings.HasSuffix(endpoint, "/am"), endpoint)
	require.NotEmpty(t, getStatus(t, endpoint).Config.Original)
	_, err = ctr.Alerts(ctx)
	require.NoError(t, err)
}

func TestWithDataRetention(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "standalone"},
		{name: "replaces-earlier-flags", opts: opts(
			testcontainers.WithCmdArgs("--config.file="+configPath, "--storage.path=/alertmanager", "--data.retention", "2h"),
			alertmanager.WithDataRetention(time.Hour),
		)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := alertmanager.Run(t.Context(), testImage, append(tt.opts, alertmanager.WithDataRetention(90*time.Minute))...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"--config.file=" + configPath, "--storage.path=/alertmanager", "--data.retention=1h30m0s"}, containerCmd(t, ctr))
		})
	}
}
