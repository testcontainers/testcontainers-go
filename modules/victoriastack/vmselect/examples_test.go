package vmselect_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vminsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVMSelect {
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

	vmstorageContainer, err := vmstorage.Run(ctx, "victoriametrics/vmstorage:v1.158.0-cluster",
		network.WithNetwork([]string{"vmstorage-0"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmstorageContainer); err != nil {
			log.Printf("failed to terminate vmstorage container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmstorage container: %s", err)
		return
	}

	// vmselect queries vmstorage on port 8401.
	vmselectContainer, err := vmselect.Run(ctx, "victoriametrics/vmselect:v1.158.0-cluster",
		network.WithNetwork([]string{"vmselect"}, nw),
		vmselect.WithStorageNodes("vmstorage-0:8401"),
		vmselect.WithLatencyOffset(0),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmselectContainer); err != nil {
			log.Printf("failed to terminate vmselect container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmselect container: %s", err)
		return
	}
	// }

	state, err := vmselectContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	selectURL, err := vmselectContainer.SelectURL(ctx, "0")
	if err != nil {
		log.Printf("failed to get select URL: %s", err)
		return
	}

	u, err := url.Parse(selectURL)
	if err != nil {
		log.Printf("failed to parse select URL: %s", err)
		return
	}

	fmt.Println(state.Running)
	fmt.Println(u.Path)

	// Output:
	// true
	// /select/0/prometheus
}

func ExampleRun_insertAndSelect() {
	// runOneLevelCluster {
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

	vmstorageContainer, err := vmstorage.Run(ctx, "victoriametrics/vmstorage:v1.158.0-cluster",
		network.WithNetwork([]string{"vmstorage-0"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmstorageContainer); err != nil {
			log.Printf("failed to terminate vmstorage container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmstorage container: %s", err)
		return
	}

	vminsertContainer, err := vminsert.Run(ctx, "victoriametrics/vminsert:v1.158.0-cluster",
		network.WithNetwork([]string{"vminsert"}, nw),
		vminsert.WithStorageNodes("vmstorage-0:8400"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vminsertContainer); err != nil {
			log.Printf("failed to terminate vminsert container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vminsert container: %s", err)
		return
	}

	vmselectContainer, err := vmselect.Run(ctx, "victoriametrics/vmselect:v1.158.0-cluster",
		network.WithNetwork([]string{"vmselect"}, nw),
		vmselect.WithStorageNodes("vmstorage-0:8401"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmselectContainer); err != nil {
			log.Printf("failed to terminate vmselect container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmselect container: %s", err)
		return
	}
	// }

	// oneLevelInsertAndSelect {
	// Ingest a sample into tenant 1:2 using the Prometheus text format.
	insertURL, err := vminsertContainer.InsertURL(ctx, "1:2")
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

	selectURL, err := vmselectContainer.SelectURL(ctx, "1:2")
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
		if err := vmstorageContainer.ForceFlush(pollCtx); err != nil {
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
