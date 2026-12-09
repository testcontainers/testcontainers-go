package vtselect_test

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
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtinsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVTSelect {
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

	storage, err := vtstorage.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		network.WithNetwork([]string{"vtstorage-0"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(storage); err != nil {
			log.Printf("failed to terminate vtstorage container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtstorage container: %s", err)
		return
	}

	// Run returns once vtselect answers queries, i.e. once every storage node
	// is reachable, so start the storage nodes first. With a latency offset
	// of 0, the searches also return the spans of the last 30 seconds.
	sel, err := vtselect.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		network.WithNetwork([]string{"vtselect"}, nw),
		vtselect.WithStorageNodes("vtstorage-0:10428"),
		vtselect.WithLatencyOffset(0),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(sel); err != nil {
			log.Printf("failed to terminate vtselect container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtselect container: %s", err)
		return
	}
	// }

	state, err := sel.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_insertAndSelect() {
	// vtInsertAndSelectSetup {
	ctx := context.Background()
	const img = "victoriametrics/victoria-traces:v0.13.0"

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

	// The storage node writes the trace ID index: the index flush interval
	// makes a trace available by its ID within a few seconds, instead of
	// about 20 seconds.
	storage, err := vtstorage.Run(ctx, img,
		network.WithNetwork([]string{"vtstorage-0"}, nw),
		vtstorage.WithIndexFlushInterval(time.Second),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(storage); err != nil {
			log.Printf("failed to terminate vtstorage container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtstorage container: %s", err)
		return
	}

	insert, err := vtinsert.Run(ctx, img,
		network.WithNetwork([]string{"vtinsert"}, nw),
		vtinsert.WithStorageNodes("vtstorage-0:10428"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(insert); err != nil {
			log.Printf("failed to terminate vtinsert container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtinsert container: %s", err)
		return
	}

	sel, err := vtselect.Run(ctx, img,
		network.WithNetwork([]string{"vtselect"}, nw),
		vtselect.WithStorageNodes("vtstorage-0:10428"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(sel); err != nil {
			log.Printf("failed to terminate vtselect container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtselect container: %s", err)
		return
	}
	// }

	// vtInsertAndSelectIngestAndQuery {
	// Send a span to vtinsert, which forwards it to the storage node.
	tracesURL, err := insert.OTLPTracesURL(ctx)
	if err != nil {
		log.Printf("failed to get OTLP traces URL: %s", err)
		return
	}

	const traceID = "5b8efff798038103d269b633813fc60c"
	if err := sendSpan(ctx, tracesURL, traceID, "checkout", "GET /cart"); err != nil {
		log.Printf("failed to send the span: %s", err)
		return
	}

	// A flush of vtinsert also flushes the storage node. The trace is found
	// by its ID once the storage node has written the trace ID index, so
	// flush and look the trace up through vtselect until it is found.
	selectEndpoint, err := sel.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vtselect endpoint: %s", err)
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var trace []byte
	for {
		if err := insert.ForceFlush(pollCtx); err != nil {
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
