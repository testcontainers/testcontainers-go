package vmanomaly_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmanomaly"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVMAnomalyContainer {
	ctx := context.Background()

	// vmanomaly requires accepting the VictoriaMetrics Enterprise Solution
	// Agreement: read it at https://victoriametrics.com/legal/esa/ first.
	vmanomalyContainer, err := vmanomaly.Run(ctx, "victoriametrics/vmanomaly:v1.33.2",
		vmanomaly.WithConfig(strings.NewReader("preset: ui\n")),
		vmanomaly.WithAcceptEULA(),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmanomalyContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vmanomalyContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

// vmanomalyConfig {

// anomalyConfig makes vmanomaly read the requests_rate series from the
// vmsingle container every second, score every new point with an online
// z-score model, and write the results, e.g. anomaly_score, back to
// vmsingle. vmanomaly replaces $VAR with the name of each result and
// $QUERY_KEY with the name of the query, here "requests".
const anomalyConfig = `schedulers:
  periodic:
    class: periodic
    fit_every: 1m
    fit_window: 10m
    infer_every: 1s
models:
  zscore:
    class: zscore_online
    z_threshold: 3
    queries: all
    schedulers: all
reader:
  class: vm
  datasource_url: http://vmsingle:8428/
  sampling_period: 1s
  queries:
    requests:
      expr: requests_rate
writer:
  class: vm
  datasource_url: http://vmsingle:8428/
  metric_format:
    __name__: $VAR
    for: $QUERY_KEY
`

// }

func ExampleRun_withVMSingle() {
	// vmanomalyWithVMSingle {
	ctx := context.Background()

	nw, err := network.New(ctx)
	if err != nil {
		log.Printf("failed to create network: %s", err)
		return
	}
	defer func() {
		if err := nw.Remove(ctx); err != nil {
			log.Printf("failed to remove network: %s", err)
		}
	}()

	// Start the datasource first: vmanomaly checks it at startup.
	vmContainer, err := vmsingle.Run(ctx, "victoriametrics/victoria-metrics:v1.158.0",
		network.WithNetwork([]string{"vmsingle"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmContainer); err != nil {
			log.Printf("failed to terminate vmsingle container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmsingle container: %s", err)
		return
	}

	vmEndpoint, err := vmContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vmsingle endpoint: %s", err)
		return
	}

	// Backfill 10 minutes of regular data, one point per second, and flush
	// it: vmanomaly fits the model on this data when it starts.
	now := time.Now()
	var baseline strings.Builder
	for i := 600; i > 0; i-- {
		ts := now.Add(-time.Duration(i) * time.Second).UnixMilli()
		fmt.Fprintf(&baseline, "requests_rate{job=\"api\"} %d %d\n", 98+i%5, ts)
	}

	if err := importPrometheus(ctx, vmEndpoint, baseline.String()); err != nil {
		log.Printf("failed to import the baseline: %s", err)
		return
	}

	if err := vmContainer.ForceFlush(ctx); err != nil {
		log.Printf("failed to flush data: %s", err)
		return
	}

	vmanomalyContainer, err := vmanomaly.Run(ctx, "victoriametrics/vmanomaly:v1.33.2",
		network.WithNetwork([]string{"vmanomaly"}, nw),
		vmanomaly.WithAcceptEULA(),
		vmanomaly.WithConfig(strings.NewReader(anomalyConfig)),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmanomalyContainer); err != nil {
			log.Printf("failed to terminate vmanomaly container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmanomaly container: %s", err)
		return
	}
	// }

	// waitForAnomaly {
	// The query returns a sample once an anomaly score of the last 5 minutes
	// is above 1. latency_offset=1ms makes the newest samples visible to it.
	queryURL := vmEndpoint + "/api/v1/query?" + url.Values{
		"query":          {`max_over_time(anomaly_score{for="requests"}[5m]) > 1`},
		"latency_offset": {"1ms"},
	}.Encode()

	// vmanomaly scores only new points, not the ones it was fitted on: send
	// a spike with the current time until its score shows up in vmsingle.
	pollCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	var score string
	for {
		spike := fmt.Sprintf("requests_rate{job=\"api\"} 500 %d\n", time.Now().UnixMilli())
		if err := importPrometheus(pollCtx, vmEndpoint, spike); err != nil {
			log.Printf("failed to import the spike: %s", err)
			return
		}

		// The flush makes the spike visible to vmanomaly, and the scores
		// that vmanomaly has written visible to the query.
		if err := vmContainer.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush data: %s", err)
			return
		}

		score, err = vmtest.QueryValue(pollCtx, queryURL)
		if err != nil {
			log.Printf("failed to query the anomaly score: %s", err)
			return
		}

		if score != "" {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for an anomaly score: %s", pollCtx.Err())
			return
		case <-time.After(500 * time.Millisecond):
		}
	}

	fmt.Println("anomaly detected:", score != "")
	// }

	// Output:
	// anomaly detected: true
}

// importPrometheusHelper {

// importPrometheus pushes samples in the Prometheus text exposition format
// to the "/api/v1/import/prometheus" API of VictoriaMetrics, whose base URL
// is endpoint.
func importPrometheus(ctx context.Context, endpoint, samples string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/api/v1/import/prometheus", strings.NewReader(samples))
	if err != nil {
		return err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	return nil
}

// }
