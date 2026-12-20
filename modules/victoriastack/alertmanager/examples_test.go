package alertmanager_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/alertmanager"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmalert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runAlertmanagerContainer {
	ctx := context.Background()

	alertmanagerContainer, err := alertmanager.Run(ctx, "prom/alertmanager:v0.35.1")
	defer func() {
		if err := testcontainers.TerminateContainer(alertmanagerContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := alertmanagerContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_withVMAlert() {
	// runAlertmanagerWithVMAlert {
	ctx := context.Background()

	nw, err := network.New(ctx)
	if err != nil {
		log.Printf("failed to create network: %s", err)
		return
	}
	defer func() {
		if err := nw.Remove(context.Background()); err != nil {
			log.Printf("failed to remove network: %s", err)
		}
	}()

	vmContainer, err := vmsingle.Run(ctx, "victoriametrics/victoria-metrics:v1.158.0",
		network.WithNetwork([]string{"vmsingle"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmsingle container: %s", err)
		return
	}

	alertmanagerContainer, err := alertmanager.Run(ctx, "prom/alertmanager:v0.35.1",
		network.WithNetwork([]string{"alertmanager"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(alertmanagerContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start alertmanager container: %s", err)
		return
	}

	rules := `groups:
  - name: example
    interval: 1s
    rules:
      - alert: AlwaysFiring
        expr: vector(1) > 0
        labels:
          severity: info
`

	vmalertContainer, err := vmalert.Run(ctx, "victoriametrics/vmalert:v1.158.0",
		network.WithNetwork([]string{"vmalert"}, nw),
		vmalert.WithDatasourceURL("http://vmsingle:8428"),
		// vmalert sends the firing alerts to Alertmanager.
		vmalert.WithNotifierURL("http://alertmanager:9093"),
		vmalert.WithRules(strings.NewReader(rules)),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmalertContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmalert container: %s", err)
		return
	}
	// }

	// waitForAlerts {
	var alerts []alertmanager.Alert

	// Wait until vmalert has evaluated the rule and sent the alert.
	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for len(alerts) == 0 {
		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for alerts: %s", pollCtx.Err())
			return
		case <-time.After(500 * time.Millisecond):
		}

		alerts, err = alertmanagerContainer.Alerts(pollCtx)
		if err != nil {
			log.Printf("failed to get alerts: %s", err)
			return
		}
	}

	for _, a := range alerts {
		fmt.Println(a.Labels["alertname"], a.Labels["severity"], a.Status.State, a.Receivers[0].Name)
	}
	// }

	// Output:
	// AlwaysFiring info active web.hook
}

func ExampleWithWebhookURL() {
	// receiveWebhookNotifications {
	ctx := context.Background()

	// A webhook receiver running on the host, recording the notifications.
	notifications := make(chan string, 10)
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var msg struct {
			Status string `json:"status"`
			Alerts []struct {
				Labels map[string]string `json:"labels"`
			} `json:"alerts"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err == nil && len(msg.Alerts) > 0 {
			notifications <- msg.Status + " " + msg.Alerts[0].Labels["alertname"]
		}
	}))
	defer receiver.Close()

	_, portStr, err := net.SplitHostPort(receiver.Listener.Addr().String())
	if err != nil {
		log.Printf("failed to get receiver port: %s", err)
		return
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		log.Printf("failed to parse receiver port: %s", err)
		return
	}

	alertmanagerContainer, err := alertmanager.Run(ctx, "prom/alertmanager:v0.35.1",
		// Expose the host port of the receiver to the container.
		testcontainers.WithHostPortAccess(port),
		alertmanager.WithWebhookURL("http://"+testcontainers.HostInternal+":"+portStr+"/hook"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(alertmanagerContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	// pushAlert {
	endpoint, err := alertmanagerContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get endpoint: %s", err)
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/api/v2/alerts",
		strings.NewReader(`[{"labels": {"alertname": "ExampleAlert"}}]`))
	if err != nil {
		log.Printf("failed to create request: %s", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("failed to push alert: %s", err)
		return
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("unexpected status code %d", resp.StatusCode)
		return
	}

	select {
	case n := <-notifications:
		fmt.Println(n)
	case <-time.After(time.Minute):
		log.Printf("no notification received")
	}
	// }

	// Output:
	// firing ExampleAlert
}
