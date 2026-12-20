package vtinsert_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtinsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVTInsert {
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

	// vtinsert sends the ingested spans to the storage node, which it reaches
	// by its network alias, on port 10428.
	insert, err := vtinsert.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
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
	// }

	state, err := insert.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_multiLevel() {
	// vtMultiLevelSetup {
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

	// Terminate the containers in the reverse order of their creation.
	var ctrs []testcontainers.Container
	defer func() {
		for _, ctr := range slices.Backward(ctrs) {
			if err := testcontainers.TerminateContainer(ctr); err != nil {
				log.Printf("failed to terminate container: %s", err)
			}
		}
	}()

	// Two lower-level clusters, e.g. one per availability zone, each made of
	// a vtstorage node and of the vtinsert and vtselect nodes that use it.
	zones := []string{"az1", "az2"}
	lowerSelects := make([]*vtselect.Container, 0, len(zones))
	for _, zone := range zones {
		storage, err := vtstorage.Run(ctx, img, network.WithNetwork([]string{zone + "-vtstorage"}, nw))
		ctrs = append(ctrs, storage)
		if err != nil {
			log.Printf("failed to start vtstorage container: %s", err)
			return
		}

		insert, err := vtinsert.Run(ctx, img,
			network.WithNetwork([]string{zone + "-vtinsert"}, nw),
			vtinsert.WithStorageNodes(zone+"-vtstorage:10428"),
		)
		ctrs = append(ctrs, insert)
		if err != nil {
			log.Printf("failed to start vtinsert container: %s", err)
			return
		}

		// By default, a vtselect node hides the spans of the last 30 seconds
		// from the searches that clients send to it: the example sets the
		// latency offset to 0 on every vtselect node it queries.
		sel, err := vtselect.Run(ctx, img,
			network.WithNetwork([]string{zone + "-vtselect"}, nw),
			vtselect.WithStorageNodes(zone+"-vtstorage:10428"),
			vtselect.WithLatencyOffset(0),
		)
		ctrs = append(ctrs, sel)
		if err != nil {
			log.Printf("failed to start vtselect container: %s", err)
			return
		}

		lowerSelects = append(lowerSelects, sel)
	}

	// The top-level vtinsert node spreads the spans across the lower-level
	// vtinsert nodes, which forward them to their own vtstorage node.
	topInsert, err := vtinsert.Run(ctx, img,
		network.WithNetwork([]string{"vtinsert"}, nw),
		vtinsert.WithStorageNodes("az1-vtinsert:10428", "az2-vtinsert:10428"),
	)
	ctrs = append(ctrs, topInsert)
	if err != nil {
		log.Printf("failed to start top-level vtinsert container: %s", err)
		return
	}

	// The top-level vtselect node queries the lower-level vtselect nodes and
	// merges their results. Only its own latency offset applies to the
	// searches it receives.
	topSelect, err := vtselect.Run(ctx, img,
		network.WithNetwork([]string{"vtselect"}, nw),
		vtselect.WithStorageNodes("az1-vtselect:10428", "az2-vtselect:10428"),
		vtselect.WithLatencyOffset(0),
	)
	ctrs = append(ctrs, topSelect)
	if err != nil {
		log.Printf("failed to start top-level vtselect container: %s", err)
		return
	}
	// }

	// vtMultiLevelIngestAndQuery {
	// Send ten traces of one span each to the top-level vtinsert node, which
	// spreads the traces across the lower-level clusters.
	tracesURL, err := topInsert.OTLPTracesURL(ctx)
	if err != nil {
		log.Printf("failed to get OTLP traces URL: %s", err)
		return
	}

	for i := range 10 {
		traceID := fmt.Sprintf("%032x", i+1)
		if err := sendSpan(ctx, tracesURL, traceID, "checkout", "GET /cart"); err != nil {
			log.Printf("failed to send the span: %s", err)
			return
		}
	}

	// A flush of the top-level vtinsert node goes through the lower-level
	// vtinsert nodes down to the vtstorage nodes. Spans that are on their way
	// between two nodes can miss it, so flush and count the spans through the
	// top-level vtselect node until all of them are found.
	topEndpoint, err := topSelect.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get top-level vtselect endpoint: %s", err)
		return
	}

	const filter = `"resource_attr:service.name":=checkout`
	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var total int
	for {
		if err := topInsert.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush spans: %s", err)
			return
		}

		total, err = countSpans(pollCtx, topEndpoint, filter)
		if err != nil {
			log.Printf("failed to count spans: %s", err)
			return
		}

		if total == 10 {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for spans: %s", pollCtx.Err())
			return
		case <-time.After(250 * time.Millisecond):
		}
	}

	fmt.Println("spans through the top-level vtselect:", total)

	// Each lower-level cluster holds a part of the spans: count them through
	// its own vtselect node.
	sum := 0
	for i, sel := range lowerSelects {
		endpoint, err := sel.HTTPEndpoint(pollCtx)
		if err != nil {
			log.Printf("failed to get vtselect endpoint: %s", err)
			return
		}

		n, err := countSpans(pollCtx, endpoint, filter)
		if err != nil {
			log.Printf("failed to count spans: %s", err)
			return
		}

		fmt.Printf("%s has spans: %t\n", zones[i], n > 0)
		sum += n
	}

	fmt.Println("spans in the lower-level clusters:", sum)
	// }

	// Output:
	// spans through the top-level vtselect: 10
	// az1 has spans: true
	// az2 has spans: true
	// spans in the lower-level clusters: 10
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

// countSpansHelper {

// countSpans returns the number of spans that match the LogsQL filter,
// counted by the VictoriaTraces node at the base URL endpoint.
func countSpans(ctx context.Context, endpoint, filter string) (int, error) {
	params := url.Values{"query": {filter + " | count() c"}}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/select/logsql/query?"+params.Encode(), http.NoBody)
	if err != nil {
		return 0, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	// The response is one JSON object, with the count as a string: {"c":"10"}.
	var row struct {
		Count string `json:"c"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&row); err != nil {
		return 0, err
	}

	return strconv.Atoi(row.Count)
}

// }
