package vlinsert_test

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
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlinsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVLInsert {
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

	storage, err := vlstorage.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		network.WithNetwork([]string{"vlstorage-0"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(storage); err != nil {
			log.Printf("failed to terminate vlstorage container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlstorage container: %s", err)
		return
	}

	// vlinsert sends the ingested logs to the storage node, which it reaches
	// by its network alias, on port 9428.
	insert, err := vlinsert.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		network.WithNetwork([]string{"vlinsert"}, nw),
		vlinsert.WithStorageNodes("vlstorage-0:9428"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(insert); err != nil {
			log.Printf("failed to terminate vlinsert container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlinsert container: %s", err)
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
	// vlMultiLevelSetup {
	ctx := context.Background()
	const img = "victoriametrics/victoria-logs:v1.55.0"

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
	// a vlstorage node and of the vlinsert and vlselect nodes that use it.
	zones := []string{"az1", "az2"}
	lowerSelects := make([]*vlselect.Container, 0, len(zones))
	for _, zone := range zones {
		storage, err := vlstorage.Run(ctx, img, network.WithNetwork([]string{zone + "-vlstorage"}, nw))
		ctrs = append(ctrs, storage)
		if err != nil {
			log.Printf("failed to start vlstorage container: %s", err)
			return
		}

		insert, err := vlinsert.Run(ctx, img,
			network.WithNetwork([]string{zone + "-vlinsert"}, nw),
			vlinsert.WithStorageNodes(zone+"-vlstorage:9428"),
		)
		ctrs = append(ctrs, insert)
		if err != nil {
			log.Printf("failed to start vlinsert container: %s", err)
			return
		}

		sel, err := vlselect.Run(ctx, img,
			network.WithNetwork([]string{zone + "-vlselect"}, nw),
			vlselect.WithStorageNodes(zone+"-vlstorage:9428"),
		)
		ctrs = append(ctrs, sel)
		if err != nil {
			log.Printf("failed to start vlselect container: %s", err)
			return
		}

		lowerSelects = append(lowerSelects, sel)
	}

	// The top-level vlinsert node spreads the logs across the lower-level
	// vlinsert nodes, which forward them to their own vlstorage node.
	topInsert, err := vlinsert.Run(ctx, img,
		network.WithNetwork([]string{"vlinsert"}, nw),
		vlinsert.WithStorageNodes("az1-vlinsert:9428", "az2-vlinsert:9428"),
	)
	ctrs = append(ctrs, topInsert)
	if err != nil {
		log.Printf("failed to start top-level vlinsert container: %s", err)
		return
	}

	// The top-level vlselect node queries the lower-level vlselect nodes and
	// merges their results.
	topSelect, err := vlselect.Run(ctx, img,
		network.WithNetwork([]string{"vlselect"}, nw),
		vlselect.WithStorageNodes("az1-vlselect:9428", "az2-vlselect:9428"),
	)
	ctrs = append(ctrs, topSelect)
	if err != nil {
		log.Printf("failed to start top-level vlselect container: %s", err)
		return
	}
	// }

	// vlMultiLevelIngestAndQuery {
	// Send one log entry for each of ten log streams to the top-level
	// vlinsert node, which spreads the streams across the lower-level
	// clusters. The "app" field is the log stream field.
	jsonLineURL, err := topInsert.JSONLineURL(ctx)
	if err != nil {
		log.Printf("failed to get JSON line URL: %s", err)
		return
	}

	var lines strings.Builder
	for i := range 10 {
		fmt.Fprintf(&lines, `{"_msg":"request served","app":"app-%d"}`+"\n", i)
	}

	if err := postJSONLines(ctx, jsonLineURL+"?_stream_fields=app", lines.String()); err != nil {
		log.Printf("failed to ingest logs: %s", err)
		return
	}

	// A flush of the top-level vlinsert node goes through the lower-level
	// vlinsert nodes down to the vlstorage nodes. Logs that are on their way
	// between two nodes can miss it, so flush and count the logs through the
	// top-level vlselect node until all of them are found.
	topEndpoint, err := topSelect.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get top-level vlselect endpoint: %s", err)
		return
	}

	const filter = `"request served"`
	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var total int
	for {
		if err := topInsert.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush logs: %s", err)
			return
		}

		total, err = countMatchingLogs(pollCtx, topEndpoint, filter)
		if err != nil {
			log.Printf("failed to count logs: %s", err)
			return
		}

		if total == 10 {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for logs: %s", pollCtx.Err())
			return
		case <-time.After(250 * time.Millisecond):
		}
	}

	fmt.Println("logs through the top-level vlselect:", total)

	// Each lower-level cluster holds a part of the logs: count them through
	// its own vlselect node.
	sum := 0
	for i, sel := range lowerSelects {
		endpoint, err := sel.HTTPEndpoint(pollCtx)
		if err != nil {
			log.Printf("failed to get vlselect endpoint: %s", err)
			return
		}

		n, err := countMatchingLogs(pollCtx, endpoint, filter)
		if err != nil {
			log.Printf("failed to count logs: %s", err)
			return
		}

		fmt.Printf("%s has logs: %t\n", zones[i], n > 0)
		sum += n
	}

	fmt.Println("logs in the lower-level clusters:", sum)
	// }

	// Output:
	// logs through the top-level vlselect: 10
	// az1 has logs: true
	// az2 has logs: true
	// logs in the lower-level clusters: 10
}

// postJSONLinesHelper {

// postJSONLines sends logs in the JSON lines format to rawURL. It sets the
// "application/stream+json" content type: VictoriaLogs stores nothing from a
// request with a form content type, the default of some HTTP clients.
func postJSONLines(ctx context.Context, rawURL, lines string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(lines))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/stream+json")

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

// countMatchingLogsHelper {

// countMatchingLogs returns the number of logs that match the LogsQL filter,
// counted by the VictoriaLogs node at the base URL endpoint.
func countMatchingLogs(ctx context.Context, endpoint, filter string) (int, error) {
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
