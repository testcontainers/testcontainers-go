package vmsingle_test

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
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
)

func ExampleRun() {
	// runVMSingleContainer {
	ctx := context.Background()

	vmContainer, err := vmsingle.Run(ctx, "victoriametrics/victoria-metrics:v1.158.0",
		vmsingle.WithRetentionPeriod("1d"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vmContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_ingestAndQuery() {
	// forceFlush {
	ctx := context.Background()

	vmContainer, err := vmsingle.Run(ctx, "victoriametrics/victoria-metrics:v1.158.0")
	defer func() {
		if err := testcontainers.TerminateContainer(vmContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}

	endpoint, err := vmContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get HTTP endpoint: %s", err)
		return
	}

	// Ingest a sample in the Prometheus text exposition format. Its timestamp
	// is a few seconds in the past, because a query without a "time" argument
	// is evaluated at the current time rounded down to the whole second, and
	// so misses a sample timestamped later in that second.
	ts := time.Now().Add(-5 * time.Second).UnixMilli()
	data := fmt.Sprintf("temperature{city=\"paris\"} 21.5 %d\n", ts)

	resp, err := http.Post(endpoint+"/api/v1/import/prometheus", "text/plain", strings.NewReader(data))
	if err != nil {
		log.Printf("failed to import data: %s", err)
		return
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		log.Printf("unexpected import status code: %d", resp.StatusCode)
		return
	}

	// Make the sample available for querying at once: on a single node one
	// flush is enough.
	if err := vmContainer.ForceFlush(ctx); err != nil {
		log.Printf("failed to flush data: %s", err)
		return
	}

	// By default, queries hide the samples newer than 30 seconds
	// (-search.latencyOffset): latency_offset=1ms makes this one return them.
	params := url.Values{
		"query":          {`temperature{city="paris"}`},
		"latency_offset": {"1ms"},
	}

	resp, err = http.Get(endpoint + "/api/v1/query?" + params.Encode())
	if err != nil {
		log.Printf("failed to query data: %s", err)
		return
	}
	defer resp.Body.Close()

	var result struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []any             `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		log.Printf("failed to decode query response: %s", err)
		return
	}

	for _, r := range result.Data.Result {
		fmt.Println(r.Metric["__name__"], r.Metric["city"], r.Value[1])
	}
	// }

	// Output:
	// temperature paris 21.5
}

func ExampleRun_withDryRun() {
	// validateConfig {
	ctx := context.Background()

	relabelConfig := `- action: drop
  source_labels: [env]
  regex: dev
`

	// With WithDryRun, VictoriaMetrics only checks its configuration files
	// and exits. Run waits for it, and returns an error if the check fails.
	vmContainer, err := vmsingle.Run(ctx, "victoriametrics/victoria-metrics:v1.158.0",
		vmsingle.WithRelabelConfig(strings.NewReader(relabelConfig)),
		vmsingle.WithDryRun(),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("invalid configuration: %s", err)
		return
	}
	// }

	fmt.Println("configuration is valid")

	// Output:
	// configuration is valid
}
