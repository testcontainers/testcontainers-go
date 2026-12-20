package vlselect_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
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
	// runVLSelect {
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

	// Run returns once vlselect answers queries, i.e. once every storage node
	// is reachable, so start the storage nodes first.
	sel, err := vlselect.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		network.WithNetwork([]string{"vlselect"}, nw),
		vlselect.WithStorageNodes("vlstorage-0:9428"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(sel); err != nil {
			log.Printf("failed to terminate vlselect container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlselect container: %s", err)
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
	// vlInsertAndSelectSetup {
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

	storage, err := vlstorage.Run(ctx, img, network.WithNetwork([]string{"vlstorage-0"}, nw))
	defer func() {
		if err := testcontainers.TerminateContainer(storage); err != nil {
			log.Printf("failed to terminate vlstorage container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlstorage container: %s", err)
		return
	}

	insert, err := vlinsert.Run(ctx, img,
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

	sel, err := vlselect.Run(ctx, img,
		network.WithNetwork([]string{"vlselect"}, nw),
		vlselect.WithStorageNodes("vlstorage-0:9428"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(sel); err != nil {
			log.Printf("failed to terminate vlselect container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlselect container: %s", err)
		return
	}
	// }

	// vlInsertAndSelectIngestAndQuery {
	// Send three log entries to vlinsert, which forwards them to the storage
	// node. The "app" field is the log stream field.
	jsonLineURL, err := insert.JSONLineURL(ctx)
	if err != nil {
		log.Printf("failed to get JSON line URL: %s", err)
		return
	}

	lines := `{"_msg":"order created","app":"shop"}` + "\n" +
		`{"_msg":"order paid","app":"shop"}` + "\n" +
		`{"_msg":"invoice sent","app":"billing"}` + "\n"
	if err := postJSONLines(ctx, jsonLineURL+"?_stream_fields=app", lines); err != nil {
		log.Printf("failed to ingest logs: %s", err)
		return
	}

	// A flush of vlinsert also flushes the storage node. Logs that are on
	// their way between the two nodes can miss it, so flush and count the
	// logs of the "shop" stream through vlselect until both are found.
	selectEndpoint, err := sel.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vlselect endpoint: %s", err)
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var count int
	for {
		if err := insert.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush logs: %s", err)
			return
		}

		count, err = countMatchingLogs(pollCtx, selectEndpoint, "app:=shop")
		if err != nil {
			log.Printf("failed to count logs: %s", err)
			return
		}

		if count == 2 {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for logs: %s", pollCtx.Err())
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
	// }

	fmt.Println(count)

	// Output:
	// 2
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

	// The response is one JSON object, with the count as a string: {"c":"2"}.
	var row struct {
		Count string `json:"c"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&row); err != nil {
		return 0, err
	}

	return strconv.Atoi(row.Count)
}

// }
