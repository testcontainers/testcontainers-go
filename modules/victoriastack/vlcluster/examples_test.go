package vlcluster_test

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

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlcluster"
)

func ExampleRun() {
	// runVLCluster {
	ctx := context.Background()

	cluster, err := vlcluster.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		vlcluster.WithStorageNodes(2),
		vlcluster.WithRetentionPeriod("1d"),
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

	state, err := cluster.VLSelect().State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)
	fmt.Println(len(cluster.VLStorages()))
	fmt.Println(cluster.InternalInsertEndpoint())

	// Output:
	// true
	// 2
	// http://vlinsert:9428
}

func ExampleRun_insertAndSelect() {
	// runInsertAndSelectVLCluster {
	ctx := context.Background()

	cluster, err := vlcluster.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		vlcluster.WithStorageNodes(2),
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

	// vlclusterInsertAndSelect {
	// Send three log entries of two log streams to vlinsert, which spreads
	// them across the vlstorage nodes. The "app" field is the log stream
	// field.
	jsonLineURL, err := cluster.JSONLineURL(ctx)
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

	// One flush is not always enough on a cluster: flush it and count the
	// logs of the "shop" stream through vlselect until both are there.
	selectEndpoint, err := cluster.SelectEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get select endpoint: %s", err)
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var count int
	for {
		if err := cluster.ForceFlush(pollCtx); err != nil {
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
