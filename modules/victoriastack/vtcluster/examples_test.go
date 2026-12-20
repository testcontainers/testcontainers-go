package vtcluster_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtcluster"
)

func ExampleRun() {
	// runVTCluster {
	ctx := context.Background()

	cluster, err := vtcluster.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		vtcluster.WithStorageNodes(2),
	)
	defer func() {
		if err := cluster.Terminate(context.Background()); err != nil {
			log.Printf("failed to terminate cluster: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start cluster: %s", err)
		return
	}
	// }

	state, err := cluster.VTSelect().State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)
	fmt.Println(len(cluster.VTStorages()))
	fmt.Println(cluster.InternalInsertEndpoint())

	// Output:
	// true
	// 2
	// http://vtinsert:10428
}

func ExampleRun_insertAndSelect() {
	// runInsertAndSelectVTCluster {
	ctx := context.Background()

	// By default, a fresh trace is hidden from the searches for 30s, and it
	// cannot be looked up by its ID for up to about 20s. With the last two
	// options, a flushed trace is searchable at once, and it is found by its
	// ID after about two seconds.
	cluster, err := vtcluster.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		vtcluster.WithStorageNodes(2),
		vtcluster.WithLatencyOffset(0),
		vtcluster.WithIndexFlushInterval(time.Second),
	)
	defer func() {
		if err := cluster.Terminate(context.Background()); err != nil {
			log.Printf("failed to terminate cluster: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start cluster: %s", err)
		return
	}
	// }

	// vtclusterInsertAndSelect {
	// Send a span to vtinsert, which forwards it to one of the vtstorage
	// nodes.
	tracesURL, err := cluster.OTLPTracesURL(ctx)
	if err != nil {
		log.Printf("failed to get OTLP traces URL: %s", err)
		return
	}

	const traceID = "5b8efff798038103d269b633813fc60c"
	if err := sendSpan(ctx, tracesURL, traceID, "checkout", "GET /cart"); err != nil {
		log.Printf("failed to send span: %s", err)
		return
	}

	// The trace cannot be looked up by its ID until the vtstorage nodes have
	// written the ID to the index, and one flush is not always enough on a
	// cluster: flush it and look the trace up through vtselect until it is
	// found.
	selectEndpoint, err := cluster.SelectEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get select endpoint: %s", err)
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var trace []byte
	for {
		if err := cluster.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush spans: %s", err)
			return
		}

		trace, err = findTrace(pollCtx, selectEndpoint, traceID)
		if err != nil {
			log.Printf("failed to look the trace up: %s", err)
			return
		}

		if trace != nil {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for spans: %s", pollCtx.Err())
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
	// }

	printTrace(trace)

	// Output:
	// checkout GET /cart
}

// sendSpanHelper {

// sendSpan sends a span with the given trace ID, service name and operation
// name to tracesURL, in the OTLP/JSON format: the trace and span IDs are hex
// strings, and the timestamps are Unix nanoseconds.
func sendSpan(ctx context.Context, tracesURL, traceID, service, operation string) error {
	end := time.Now()
	body := fmt.Sprintf(`{"resourceSpans": [{
		"resource": {"attributes": [{"key": "service.name", "value": {"stringValue": %q}}]},
		"scopeSpans": [{"spans": [{
			"traceId": %q, "spanId": "00f067aa0ba902b7", "name": %q, "kind": 2,
			"startTimeUnixNano": "%d", "endTimeUnixNano": "%d"
		}]}]
	}]}`, service, traceID, operation, end.Add(-50*time.Millisecond).UnixNano(), end.UnixNano())

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tracesURL, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	return nil
}

// }

// findTraceHelper {

// findTrace gets the trace with the given ID from the Jaeger API at the
// VictoriaTraces base URL endpoint. It returns a nil body while the trace is
// not found.
func findTrace(ctx context.Context, endpoint, traceID string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/select/jaeger/api/traces/"+traceID, http.NoBody)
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

	switch resp.StatusCode {
	case http.StatusOK:
		return body, nil
	case http.StatusNotFound:
		return nil, nil
	default:
		return nil, fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, body)
	}
}

// }

// printTrace prints the service and operation names of the spans of a
// Jaeger API trace response.
func printTrace(body []byte) {
	var result struct {
		Data []struct {
			Spans []struct {
				OperationName string `json:"operationName"`
				ProcessID     string `json:"processID"`
			} `json:"spans"`
			Processes map[string]struct {
				ServiceName string `json:"serviceName"`
			} `json:"processes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		log.Printf("failed to decode the trace: %s", err)
		return
	}

	for _, trace := range result.Data {
		for _, s := range trace.Spans {
			fmt.Println(trace.Processes[s.ProcessID].ServiceName, s.OperationName)
		}
	}
}
