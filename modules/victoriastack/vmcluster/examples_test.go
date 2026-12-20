package vmcluster_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmcluster"
)

func ExampleRun() {
	// runVMCluster {
	ctx := context.Background()

	// Two vmstorage nodes, and a copy of every sample on each of them.
	cluster, err := vmcluster.Run(ctx,
		"victoriametrics/vmstorage:v1.158.0-cluster",
		"victoriametrics/vminsert:v1.158.0-cluster",
		"victoriametrics/vmselect:v1.158.0-cluster",
		vmcluster.WithStorageNodes(2),
		vmcluster.WithReplicationFactor(2),
		vmcluster.WithDedupMinScrapeInterval(time.Millisecond),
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

	state, err := cluster.VMSelect().State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)
	fmt.Println(len(cluster.VMStorages()))
	fmt.Println(cluster.InternalSelectURL("0"))

	// Output:
	// true
	// 2
	// http://vmselect:8481/select/0/prometheus
}

func ExampleRun_insertAndSelect() {
	// runDefaultVMCluster {
	ctx := context.Background()

	// Without options, the cluster has one vmstorage, one vminsert and one
	// vmselect node.
	cluster, err := vmcluster.Run(ctx,
		"victoriametrics/vmstorage:v1.158.0-cluster",
		"victoriametrics/vminsert:v1.158.0-cluster",
		"victoriametrics/vmselect:v1.158.0-cluster",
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

	// clusterInsertAndSelect {
	// Ingest a sample into tenant 1:2 using the Prometheus text format.
	insertURL, err := cluster.InsertURL(ctx, "1:2")
	if err != nil {
		log.Printf("failed to get insert URL: %s", err)
		return
	}

	resp, err := http.Post(insertURL+"/api/v1/import/prometheus", "text/plain",
		strings.NewReader(`temperature{room="kitchen"} 21.5`+"\n"))
	if err != nil {
		log.Printf("failed to insert data: %s", err)
		return
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		log.Printf("unexpected status code: %d", resp.StatusCode)
		return
	}

	selectURL, err := cluster.SelectURL(ctx, "1:2")
	if err != nil {
		log.Printf("failed to get select URL: %s", err)
		return
	}

	queryURL := selectURL + "/api/v1/query?" + url.Values{
		"query": {"temperature"},
		// Do not hide the most recent samples (-search.latencyOffset is 30s by default).
		"latency_offset": {"1ms"},
	}.Encode()

	// vminsert sends samples to vmstorage asynchronously, and the default
	// query time is rounded down to the whole second, so flush and query
	// until the sample is searchable.
	pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var result string
	for {
		if err := cluster.ForceFlush(pollCtx); err != nil {
			log.Printf("failed to flush data: %s", err)
			return
		}

		result, err = vmtest.QueryValue(pollCtx, queryURL)
		if err != nil {
			log.Printf("failed to query data: %s", err)
			return
		}

		if result != "" {
			break
		}

		select {
		case <-pollCtx.Done():
			log.Printf("timed out waiting for the sample: %s", pollCtx.Err())
			return
		case <-time.After(250 * time.Millisecond):
		}
	}

	fmt.Println(result)
	// }

	// Output:
	// 21.5
}
