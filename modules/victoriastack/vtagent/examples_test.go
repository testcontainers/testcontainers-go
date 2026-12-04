package vtagent_test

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
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtcluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVTAgentContainer {
	ctx := context.Background()

	// vtagent does not start without a remote write URL. Nothing listens at
	// this one, which is fine here: vtagent starts anyway, and retries until
	// the storage is reachable.
	vtagentContainer, err := vtagent.Run(ctx, "victoriametrics/vtagent:v0.13.0",
		vtagent.WithRemoteWriteURL("http://vtsingle:10428/insert/opentelemetry/v1/traces"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vtagentContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vtagentContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_remoteWriteToVTSingle() {
	// vtagentToVTSingle {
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

	// The index flush interval makes a trace available by its ID within a
	// few seconds, instead of about 20 seconds.
	vtContainer, err := vtsingle.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		network.WithNetwork([]string{"vtsingle"}, nw),
		vtsingle.WithIndexFlushInterval(time.Second),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vtContainer); err != nil {
			log.Printf("failed to terminate vtsingle container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtsingle container: %s", err)
		return
	}

	// vtagent reaches VictoriaTraces by its network alias.
	vtagentContainer, err := vtagent.Run(ctx, "victoriametrics/vtagent:v0.13.0",
		network.WithNetwork([]string{"vtagent"}, nw),
		vtagent.WithRemoteWriteURL("http://vtsingle:10428/insert/opentelemetry/v1/traces"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vtagentContainer); err != nil {
			log.Printf("failed to terminate vtagent container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtagent container: %s", err)
		return
	}

	// Send a span to vtagent, which forwards it to VictoriaTraces.
	tracesURL, err := vtagentContainer.OTLPTracesURL(ctx)
	if err != nil {
		log.Printf("failed to get OTLP traces URL: %s", err)
		return
	}

	const traceID = "4bf92f3577b34da6a3ce929b0e0e4736"
	if err := sendSpan(ctx, tracesURL, traceID, "checkout", "GET /cart"); err != nil {
		log.Printf("failed to send the span: %s", err)
		return
	}

	// vtagent forwards the span within about a second: flush VictoriaTraces
	// and look the trace up until it is there.
	vtEndpoint, err := vtContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vtsingle endpoint: %s", err)
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var trace []byte
	for {
		if err := vtContainer.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush spans: %s", err)
			return
		}

		trace, err = findTrace(pollCtx, vtEndpoint, traceID)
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

func ExampleRun_remoteWriteToVTCluster() {
	// vtagentToVTCluster {
	ctx := context.Background()

	// The index flush interval makes a trace available by its ID within a
	// few seconds, instead of about 20 seconds.
	cluster, err := vtcluster.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		vtcluster.WithStorageNodes(2),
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

	// Attach vtagent to the cluster network and send the spans to vtinsert.
	vtagentContainer, err := vtagent.Run(ctx, "victoriametrics/vtagent:v0.13.0",
		network.WithNetwork([]string{"vtagent"}, cluster.Network()),
		vtagent.WithRemoteWriteURL(cluster.InternalInsertEndpoint()+"/insert/opentelemetry/v1/traces"),
	)
	// Deferred after the cluster termination, so it runs first: the cluster
	// network can only be removed once vtagent is detached from it.
	defer func() {
		if err := testcontainers.TerminateContainer(vtagentContainer); err != nil {
			log.Printf("failed to terminate vtagent container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vtagent container: %s", err)
		return
	}

	tracesURL, err := vtagentContainer.OTLPTracesURL(ctx)
	if err != nil {
		log.Printf("failed to get OTLP traces URL: %s", err)
		return
	}

	const traceID = "5b8efff798038103d269b633813fc60c"
	if err := sendSpan(ctx, tracesURL, traceID, "orders", "POST /orders"); err != nil {
		log.Printf("failed to send the span: %s", err)
		return
	}

	// Flush the cluster and look the trace up through vtselect until it is
	// there.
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
	// orders POST /orders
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
