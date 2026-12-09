package vlagent_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlagent"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlcluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVLAgentContainer {
	ctx := context.Background()

	// vlagent does not start without a remote write URL. Nothing listens at
	// this one, which is fine here: vlagent starts anyway, and retries until
	// the storage is reachable.
	vlagentContainer, err := vlagent.Run(ctx, "victoriametrics/vlagent:v1.55.0",
		vlagent.WithRemoteWriteURL("http://vlsingle:9428/insert/native"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vlagentContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vlagentContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_remoteWriteToVLSingle() {
	// vlagentToVLSingle {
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

	vlContainer, err := vlsingle.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		network.WithNetwork([]string{"vlsingle"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vlContainer); err != nil {
			log.Printf("failed to terminate vlsingle container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlsingle container: %s", err)
		return
	}

	// vlagent reaches VictoriaLogs by its network alias.
	vlagentContainer, err := vlagent.Run(ctx, "victoriametrics/vlagent:v1.55.0",
		network.WithNetwork([]string{"vlagent"}, nw),
		vlagent.WithRemoteWriteURL("http://vlsingle:9428/insert/native"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vlagentContainer); err != nil {
			log.Printf("failed to terminate vlagent container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlagent container: %s", err)
		return
	}

	// Push a log entry to vlagent, which forwards it to VictoriaLogs.
	jsonLineURL, err := vlagentContainer.JSONLineURL(ctx)
	if err != nil {
		log.Printf("failed to get JSON line URL: %s", err)
		return
	}

	entry := `{"_msg":"user logged in","app":"shop"}` + "\n"
	if err := postJSONLines(ctx, jsonLineURL+"?_stream_fields=app", entry); err != nil {
		log.Printf("failed to push the log entry: %s", err)
		return
	}

	// vlagent forwards the entry within about a second: flush VictoriaLogs
	// and query it until the entry is there.
	vlEndpoint, err := vlContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get vlsingle endpoint: %s", err)
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var messages []string
	for {
		if err := vlContainer.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush logs: %s", err)
			return
		}

		messages, err = queryMessages(pollCtx, vlEndpoint, "app:=shop", nil)
		if err != nil {
			log.Printf("failed to query logs: %s", err)
			return
		}

		if len(messages) > 0 {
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

	fmt.Println(messages)

	// Output:
	// [user logged in]
}

func ExampleRun_remoteWriteToVLCluster() {
	// vlagentToVLCluster {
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

	// Attach vlagent to the cluster network and send the logs to vlinsert.
	// The remote write headers put them in the tenant 1:2.
	vlagentContainer, err := vlagent.Run(ctx, "victoriametrics/vlagent:v1.55.0",
		network.WithNetwork([]string{"vlagent"}, cluster.Network()),
		vlagent.WithRemoteWriteURL(cluster.InternalInsertEndpoint()+"/insert/native"),
		testcontainers.WithCmdArgs("-remoteWrite.headers=AccountID:1^^ProjectID:2"),
	)
	// Deferred after the cluster termination, so it runs first: the cluster
	// network can only be removed once vlagent is detached from it.
	defer func() {
		if err := testcontainers.TerminateContainer(vlagentContainer); err != nil {
			log.Printf("failed to terminate vlagent container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vlagent container: %s", err)
		return
	}

	jsonLineURL, err := vlagentContainer.JSONLineURL(ctx)
	if err != nil {
		log.Printf("failed to get JSON line URL: %s", err)
		return
	}

	entries := `{"_msg":"payment accepted","app":"billing"}` + "\n" +
		`{"_msg":"payment refunded","app":"billing"}` + "\n"
	if err := postJSONLines(ctx, jsonLineURL+"?_stream_fields=app", entries); err != nil {
		log.Printf("failed to push the log entries: %s", err)
		return
	}

	// Flush the cluster and query vlselect, in the tenant 1:2, until both
	// entries are there.
	selectEndpoint, err := cluster.SelectEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get select endpoint: %s", err)
		return
	}

	tenant := http.Header{"AccountID": {"1"}, "ProjectID": {"2"}}

	pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var messages []string
	for {
		if err := cluster.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush logs: %s", err)
			return
		}

		messages, err = queryMessages(pollCtx, selectEndpoint, "app:=billing | sort by (_msg)", tenant)
		if err != nil {
			log.Printf("failed to query logs: %s", err)
			return
		}

		if len(messages) == 2 {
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

	fmt.Println(messages)

	// Output:
	// [payment accepted payment refunded]
}

// postJSONLinesHelper {

// postJSONLines sends logs in the JSON lines format to rawURL. It sets the
// "application/stream+json" content type: vlagent forwards nothing from a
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

// queryMessagesHelper {

// queryMessages runs a LogsQL query at the VictoriaLogs base URL endpoint and
// returns the "_msg" field of the matching logs. If tenant is not nil, its
// "AccountID" and "ProjectID" headers select the tenant to query.
func queryMessages(ctx context.Context, endpoint, query string, tenant http.Header) ([]string, error) {
	params := url.Values{"query": {query}}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/select/logsql/query?"+params.Encode(), http.NoBody)
	if err != nil {
		return nil, err
	}
	for name, values := range tenant {
		req.Header[name] = values
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	// The response holds one JSON object per matching log entry.
	var messages []string
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var row map[string]string
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			return nil, err
		}

		messages = append(messages, row["_msg"])
	}

	return messages, scanner.Err()
}

// }
