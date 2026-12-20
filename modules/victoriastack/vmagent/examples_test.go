package vmagent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVMAgentContainer {
	ctx := context.Background()

	// vmagent does not start without a remote write URL. Nothing listens at
	// this one, which is fine here: vmagent starts anyway, and retries until
	// the storage is reachable.
	vmagentContainer, err := vmagent.Run(ctx, "victoriametrics/vmagent:v1.158.0",
		vmagent.WithRemoteWriteURL("http://vmsingle:8428/api/v1/write"),
		vmagent.WithRemoteWriteLabels(map[string]string{"env": "test"}),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmagentContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vmagentContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_remoteWriteToVMSingle() {
	// vmagentRemoteWrite {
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
			log.Printf("failed to terminate vmsingle container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmsingle container: %s", err)
		return
	}

	// vmagent reaches VictoriaMetrics by its network alias.
	vmagentContainer, err := vmagent.Run(ctx, "victoriametrics/vmagent:v1.158.0",
		network.WithNetwork([]string{"vmagent"}, nw),
		vmagent.WithRemoteWriteURL("http://vmsingle:8428/api/v1/write"),
		vmagent.WithRemoteWriteLabels(map[string]string{"env": "test"}),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmagentContainer); err != nil {
			log.Printf("failed to terminate vmagent container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmagent container: %s", err)
		return
	}

	// Push a sample to vmagent, which forwards it to VictoriaMetrics.
	vmagentEndpoint, err := vmagentContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vmagent endpoint: %s", err)
		return
	}

	if err := importPrometheus(ctx, vmagentEndpoint, "temperature{city=\"paris\"} 21.5\n"); err != nil {
		log.Printf("failed to push the sample: %s", err)
		return
	}

	vmEndpoint, err := vmContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vmsingle endpoint: %s", err)
		return
	}

	queryURL := vmEndpoint + "/api/v1/query?" + url.Values{
		// The query selects the sample by the label that vmagent adds to it.
		"query": {`temperature{city="paris",env="test"}`},
		// Do not hide the most recent samples (-search.latencyOffset is 30s by default).
		"latency_offset": {"1ms"},
	}.Encode()

	// vmagent forwards the sample within about a second: flush
	// VictoriaMetrics and query it until the sample is there.
	pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var result string
	for {
		if err := vmContainer.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush data: %s", err)
			return
		}

		result, err = vmtest.QueryValue(pollCtx, queryURL)
		if err != nil {
			log.Printf("failed to query data: %s", err)
			return
		}

		if result != "" {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for the sample: %s", pollCtx.Err())
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
	// }

	fmt.Println(result)

	// Output:
	// 21.5
}

func ExampleRun_scrapeConfig() {
	// vmagentScrapeConfig {
	ctx := context.Background()

	// vmagent scrapes its own metrics every second.
	scrapeConfig := `scrape_configs:
  - job_name: self
    scrape_interval: 1s
    static_configs:
      - targets: ["localhost:8429"]
`

	// Nothing listens at the remote write URL: this example only looks at
	// the scrape target.
	vmagentContainer, err := vmagent.Run(ctx, "victoriametrics/vmagent:v1.158.0",
		vmagent.WithRemoteWriteURL("http://vmsingle:8428/api/v1/write"),
		vmagent.WithScrapeConfig(strings.NewReader(scrapeConfig)),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmagentContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	endpoint, err := vmagentContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get endpoint: %s", err)
		return
	}

	// Wait until the first scrape of the target is done.
	pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var targets []target
	for {
		targets, err = activeTargets(pollCtx, endpoint)
		if err != nil {
			log.Printf("failed to get targets: %s", err)
			return
		}

		if len(targets) > 0 && targets[0].Health == "up" {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for the first successful scrape: %s", pollCtx.Err())
			return
		case <-time.After(250 * time.Millisecond):
		}
	}

	for _, t := range targets {
		fmt.Println(t.Labels["job"], t.Labels["instance"], t.Health)
	}

	// Output:
	// self localhost:8429 up
}

// importPrometheusHelper {

// importPrometheus pushes samples in the Prometheus text exposition format
// to the "/api/v1/import/prometheus" API of vmagent, whose base URL is
// endpoint.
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

// target is a scrape target, as the "/api/v1/targets" API of vmagent
// describes it.
type target struct {
	Labels map[string]string `json:"labels"`
	Health string            `json:"health"`
}

// activeTargets returns the scrape targets of vmagent, whose base URL is
// endpoint.
func activeTargets(ctx context.Context, endpoint string) ([]target, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/v1/targets", http.NoBody)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	var response struct {
		Data struct {
			ActiveTargets []target `json:"activeTargets"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, err
	}

	return response.Data.ActiveTargets, nil
}
