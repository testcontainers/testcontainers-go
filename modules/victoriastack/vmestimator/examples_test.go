package vmestimator_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmestimator"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVMEstimatorContainer {
	ctx := context.Background()

	vmestimatorContainer, err := vmestimator.Run(ctx, "victoriametrics/vmestimator:v0.1.19",
		vmestimator.WithConfig(strings.NewReader("streams:\n  - interval: 5m\n")),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmestimatorContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vmestimatorContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_withVMAgent() {
	// runVMEstimatorWithVMAgent {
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

	// Estimate the number of series per job over a 10-minute window.
	config := `streams:
  - interval: 10m
    group_by: ["job"]
`

	vmestimatorContainer, err := vmestimator.Run(ctx, "victoriametrics/vmestimator:v0.1.19",
		network.WithNetwork([]string{"vmestimator"}, nw),
		vmestimator.WithConfig(strings.NewReader(config)),
		testcontainers.WithCmdArgs("-cardinalityMetrics.cacheTTL=0"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmestimatorContainer); err != nil {
			log.Printf("failed to terminate vmestimator container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmestimator container: %s", err)
		return
	}

	// vmestimator only accepts compressed Prometheus remote write requests,
	// so push the data through vmagent. vmestimator counts the same labels in
	// another order as another series: "-sortLabels" makes vmagent sort them.
	vmagentContainer, err := vmagent.Run(ctx, "victoriametrics/vmagent:v1.158.0",
		network.WithNetwork([]string{"vmagent"}, nw),
		vmagent.WithRemoteWriteURL("http://vmestimator:8490/api/v1/write"),
		testcontainers.WithCmdArgs("-sortLabels"),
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
	// }

	// cardinalityThroughVMAgent {
	vmagentEndpoint, err := vmagentContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vmagent endpoint: %s", err)
		return
	}

	// Push the series of two jobs to vmagent.
	data := `up{job="api",instance="api-1"} 1
up{job="api",instance="api-2"} 1
up{job="api",instance="api-3"} 1
up{job="db",instance="db-1"} 1
`

	resp, err := http.Post(vmagentEndpoint+"/api/v1/import/prometheus", "text/plain", strings.NewReader(data))
	if err != nil {
		log.Printf("failed to import data: %s", err)
		return
	}
	resp.Body.Close()

	metricsURL, err := vmestimatorContainer.MetricsURL(ctx)
	if err != nil {
		log.Printf("failed to get metrics URL: %s", err)
		return
	}

	const (
		apiEstimate = `cardinality_estimate{interval="10m0s",filter="",group_by_keys="job",group_by_values="api",by_job="api"} 3`
		dbEstimate  = `cardinality_estimate{interval="10m0s",filter="",group_by_keys="job",group_by_values="db",by_job="db"} 1`
	)

	// vmagent sends the data asynchronously, and vmestimator caches its
	// metrics page for a second, so poll until the estimates are there.
	pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var estimates []string
	for {
		estimates, err = cardinalityEstimates(pollCtx, metricsURL)
		if err != nil {
			log.Printf("failed to get estimates: %s", err)
			return
		}

		if slices.Contains(estimates, apiEstimate) && slices.Contains(estimates, dbEstimate) {
			break
		}
		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for estimates: %s", pollCtx.Err())
			return
		case <-time.After(500 * time.Millisecond):
		}
	}

	// The "__group__" line has the number of groups, here the number of jobs.
	for _, estimate := range estimates {
		fmt.Println(estimate)
	}
	// }

	// Output:
	// cardinality_estimate{interval="10m0s",filter="",group_by_keys="__group__",group_by_values="job"} 2
	// cardinality_estimate{interval="10m0s",filter="",group_by_keys="job",group_by_values="api",by_job="api"} 3
	// cardinality_estimate{interval="10m0s",filter="",group_by_keys="job",group_by_values="db",by_job="db"} 1
}

func ExampleRun_withStorageNodes() {
	// selectorMode {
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

	// A storage node, which receives the data and keeps the estimator state,
	// counts all series over a five-minute window.
	storageContainer, err := vmestimator.Run(ctx, "victoriametrics/vmestimator:v0.1.19",
		network.WithNetwork([]string{"vmestimator-storage-0"}, nw),
		vmestimator.WithConfig(strings.NewReader("streams:\n  - interval: 5m\n")),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(storageContainer); err != nil {
			log.Printf("failed to terminate storage container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start storage container: %s", err)
		return
	}

	// A selector, which merges the estimates of all its storage nodes.
	selectorContainer, err := vmestimator.Run(ctx, "victoriametrics/vmestimator:v0.1.19",
		network.WithNetwork([]string{"vmestimator-selector"}, nw),
		vmestimator.WithStorageNodes("http://vmestimator-storage-0:8490"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(selectorContainer); err != nil {
			log.Printf("failed to terminate selector container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start selector container: %s", err)
		return
	}

	// The metrics page of the selector has the streams of the storage node.
	// Their estimates are 0, because nothing was written to the storage node.
	metricsURL, err := selectorContainer.MetricsURL(ctx)
	if err != nil {
		log.Printf("failed to get metrics URL: %s", err)
		return
	}

	estimates, err := cardinalityEstimates(ctx, metricsURL)
	if err != nil {
		log.Printf("failed to get estimates: %s", err)
		return
	}

	for _, estimate := range estimates {
		fmt.Println(estimate)
	}
	// }

	// Output:
	// cardinality_estimate{interval="5m0s",filter="",group_by_keys="__global__"} 0
}

// cardinalityEstimatesHelper {

// cardinalityEstimates returns the "cardinality_estimate" lines of the
// vmestimator metrics page at metricsURL. The lines are sorted, because the
// page lists them in no particular order.
func cardinalityEstimates(ctx context.Context, metricsURL string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metricsURL, http.NoBody)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, body)
	}

	var estimates []string
	for line := range strings.Lines(string(body)) {
		if strings.HasPrefix(line, "cardinality_estimate{") && strings.Contains(line, "} ") {
			estimates = append(estimates, strings.TrimSpace(line))
		}
	}
	slices.Sort(estimates)

	return estimates, nil
}

// }
