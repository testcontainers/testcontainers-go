package vtsingle_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtsingle"
)

func ExampleRun() {
	// runVTSingleContainer {
	ctx := context.Background()

	vtContainer, err := vtsingle.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		vtsingle.WithRetentionPeriod("1d"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vtContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vtContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_ingestAndQuery() {
	// vtsingleIngestAndQuery {
	ctx := context.Background()

	// By default, a fresh trace is hidden from the searches for 30s, and it
	// cannot be looked up by its ID for up to about 20s. With these two
	// options, a flushed trace is searchable at once, and it is found by its
	// ID after about two seconds.
	vtContainer, err := vtsingle.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		vtsingle.WithLatencyOffset(0),
		vtsingle.WithIndexFlushInterval(time.Second),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vtContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}

	tracesURL, err := vtContainer.OTLPTracesURL(ctx)
	if err != nil {
		log.Printf("failed to get OTLP traces URL: %s", err)
		return
	}

	const traceID = "4bf92f3577b34da6a3ce929b0e0e4736"
	if err := sendSpan(ctx, tracesURL, traceID, "checkout", "GET /cart"); err != nil {
		log.Printf("failed to send span: %s", err)
		return
	}

	endpoint, err := vtContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get HTTP endpoint: %s", err)
		return
	}

	// The trace cannot be looked up by its ID until the trace ID is in the
	// index, so flush and look it up again until it is found.
	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var trace []byte
	for {
		if err := vtContainer.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush spans: %s", err)
			return
		}

		if trace, err = findTrace(pollCtx, endpoint, traceID); err != nil {
			log.Printf("failed to look up trace: %s", err)
			return
		}

		if trace != nil {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for spans: %s", pollCtx.Err())
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
	// }

	printTrace(trace)

	// Output:
	// checkout GET /cart
}

func ExampleRun_logsQL() {
	// vtsingleLogsQL {
	ctx := context.Background()

	vtContainer, err := vtsingle.Run(ctx, "victoriametrics/victoria-traces:v0.13.0")
	defer func() {
		if err := testcontainers.TerminateContainer(vtContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}

	tracesURL, err := vtContainer.OTLPTracesURL(ctx)
	if err != nil {
		log.Printf("failed to get OTLP traces URL: %s", err)
		return
	}

	if err := sendSpan(ctx, tracesURL, "0af7651916cd43dd8448eb211c80319c", "payments", "charge"); err != nil {
		log.Printf("failed to send span: %s", err)
		return
	}

	// Make the span available for querying at once: on a single node one
	// flush is enough.
	if err := vtContainer.ForceFlush(ctx); err != nil {
		log.Printf("failed to flush spans: %s", err)
		return
	}

	endpoint, err := vtContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get HTTP endpoint: %s", err)
		return
	}

	// Every span is a log entry. A field name with a colon must be quoted in
	// a filter. Without disable_latency_offset=1, the query would skip the
	// span for 30 seconds, the default -search.latencyOffset.
	params := url.Values{
		"query":                  {`"resource_attr:service.name":=payments | fields trace_id, name`},
		"disable_latency_offset": {"1"},
	}

	resp, err := http.Get(endpoint + "/select/logsql/query?" + params.Encode())
	if err != nil {
		log.Printf("failed to query spans: %s", err)
		return
	}
	defer resp.Body.Close()

	// The response holds one JSON object per matching span.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("failed to read query response: %s", err)
		return
	}

	fmt.Print(string(body))
	// }

	// Output:
	// {"trace_id":"0af7651916cd43dd8448eb211c80319c","name":"charge"}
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
