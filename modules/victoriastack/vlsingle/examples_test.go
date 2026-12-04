package vlsingle_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlsingle"
)

func ExampleRun() {
	// runVLSingleContainer {
	ctx := context.Background()

	vlContainer, err := vlsingle.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		vlsingle.WithRetentionPeriod("1d"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vlContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vlContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_ingestAndQuery() {
	// vlsingleIngestAndQuery {
	ctx := context.Background()

	vlContainer, err := vlsingle.Run(ctx, "victoriametrics/victoria-logs:v1.55.0")
	defer func() {
		if err := testcontainers.TerminateContainer(vlContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}

	jsonLineURL, err := vlContainer.JSONLineURL(ctx)
	if err != nil {
		log.Printf("failed to get JSON line URL: %s", err)
		return
	}

	// Two log entries in the JSON lines format: one JSON object per line.
	now := time.Now()
	lines := fmt.Sprintf(
		`{"_time":%q,"_msg":"user logged in","app":"shop"}`+"\n"+
			`{"_time":%q,"_msg":"payment failed","app":"shop"}`+"\n",
		now.Add(-time.Second).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)

	// "app" is the log stream field. The content type must not be a form type,
	// or VictoriaLogs would store nothing.
	resp, err := http.Post(jsonLineURL+"?_stream_fields=app", "application/stream+json", strings.NewReader(lines))
	if err != nil {
		log.Printf("failed to ingest logs: %s", err)
		return
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("unexpected ingestion status code: %d", resp.StatusCode)
		return
	}

	// Make the logs available for querying at once: on a single node one
	// flush is enough.
	if err := vlContainer.ForceFlush(ctx); err != nil {
		log.Printf("failed to flush logs: %s", err)
		return
	}

	endpoint, err := vlContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get HTTP endpoint: %s", err)
		return
	}

	// The results are unordered, so sort them by time.
	params := url.Values{"query": {"app:=shop | sort by (_time) | fields _msg"}}

	resp, err = http.Get(endpoint + "/select/logsql/query?" + params.Encode())
	if err != nil {
		log.Printf("failed to query logs: %s", err)
		return
	}
	defer resp.Body.Close()

	// The response holds one JSON object per matching log entry.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("failed to read query response: %s", err)
		return
	}

	fmt.Print(string(body))
	// }

	// Output:
	// {"_msg":"user logged in"}
	// {"_msg":"payment failed"}
}
