package vmalert_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmalert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVMAlertContainer {
	ctx := context.Background()

	vmalertContainer, err := vmalert.Run(ctx, "victoriametrics/vmalert:v1.158.0",
		// A datasource URL is required. Nothing answers at this one, which
		// does not prevent vmalert from starting.
		vmalert.WithDatasourceURL("http://vmsingle:8428"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmalertContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vmalertContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_withVMSingle() {
	// runVMAlertWithVMSingle {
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

	rules := `groups:
  - name: example
    interval: 1s
    rules:
      - record: example:answer
        expr: vector(42)
      - alert: AlwaysFiring
        expr: vector(1) > 0
        labels:
          severity: info
`

	vmalertContainer, err := vmalert.Run(ctx, "victoriametrics/vmalert:v1.158.0",
		network.WithNetwork([]string{"vmalert"}, nw),
		// vmalert reaches VictoriaMetrics by its network alias.
		vmalert.WithDatasourceURL("http://vmsingle:8428"),
		vmalert.WithRemoteWriteURL("http://vmsingle:8428"),
		vmalert.WithRules(strings.NewReader(rules)),
		testcontainers.WithCmdArgs("-notifier.blackhole"),
		vmalert.WithExternalLabels(map[string]string{"env": "test"}),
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

	// waitForAlert {
	vmalertEndpoint, err := vmalertContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vmalert endpoint: %s", err)
		return
	}

	var alerts struct {
		Data struct {
			Alerts []struct {
				Name   string            `json:"name"`
				State  string            `json:"state"`
				Labels map[string]string `json:"labels"`
			} `json:"alerts"`
		} `json:"data"`
	}

	// Wait until vmalert has evaluated the alerting rule.
	alertsCtx, cancelAlerts := context.WithTimeout(ctx, 20*time.Second)
	defer cancelAlerts()
	for len(alerts.Data.Alerts) == 0 {
		select {
		case <-alertsCtx.Done():
			log.Printf("timed out waiting for alerts: %s", alertsCtx.Err())
			return
		case <-time.After(500 * time.Millisecond):
		}

		if err := getJSONInto(alertsCtx, vmalertEndpoint+"/api/v1/alerts", &alerts); err != nil {
			log.Printf("failed to get alerts: %s", err)
			return
		}
	}

	for _, a := range alerts.Data.Alerts {
		fmt.Println(a.Name, a.State, a.Labels["severity"], a.Labels["env"])
	}
	// }

	// recordedSeries {
	vmEndpoint, err := vmContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vmsingle endpoint: %s", err)
		return
	}

	// A series, as the export API of VictoriaMetrics returns it.
	var series struct {
		Metric map[string]string `json:"metric"`
		Values []float64         `json:"values"`
	}

	// vmalert sends the result of the recording rule to VictoriaMetrics in
	// the background: flush and export the series until it is there.
	seriesCtx, cancelSeries := context.WithTimeout(ctx, 20*time.Second)
	defer cancelSeries()
	for len(series.Values) == 0 {
		select {
		case <-seriesCtx.Done():
			log.Printf("timed out waiting for the recorded series: %s", seriesCtx.Err())
			return
		case <-time.After(500 * time.Millisecond):
		}

		if err := vmContainer.ForceFlush(seriesCtx); err != nil {
			log.Printf("failed to flush data: %s", err)
			return
		}

		if err := getJSONInto(seriesCtx, vmEndpoint+"/api/v1/export?match[]=example:answer", &series); err != nil {
			log.Printf("failed to export series: %s", err)
			return
		}
	}

	fmt.Println(series.Metric["__name__"], series.Metric["env"], series.Values[0])
	// }

	// Output:
	// AlwaysFiring firing info test
	// example:answer test 42
}

// getJSONIntoHelper {

// getJSONInto sends a GET request to rawURL and decodes the JSON response
// into v, or returns an error if the status code is not 200 OK. An empty
// response body, which the export API returns when no series matches, leaves
// v unchanged.
func getJSONInto(ctx context.Context, rawURL string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, body)
	}

	if len(body) == 0 {
		return nil
	}

	return json.Unmarshal(body, v)
}

// }
