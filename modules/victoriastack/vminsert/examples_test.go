package vminsert_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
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
	// runVMInsert {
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

	// vminsert sends the data to vmstorage on port 8400.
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
	// }

	state, err := vminsertContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	remoteWriteURL, err := vminsertContainer.RemoteWriteURL(ctx, "0")
	if err != nil {
		log.Printf("failed to get remote write URL: %s", err)
		return
	}

	u, err := url.Parse(remoteWriteURL)
	if err != nil {
		log.Printf("failed to parse remote write URL: %s", err)
		return
	}

	fmt.Println(state.Running)
	fmt.Println(u.Path)

	// Output:
	// true
	// /insert/0/prometheus/api/v1/write
}

func ExampleRun_multiLevel() {
	// multiLevelCluster {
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

	// Terminate the containers in the reverse order of their creation.
	var containers []testcontainers.Container
	defer func() {
		for _, ctr := range slices.Backward(containers) {
			if err := testcontainers.TerminateContainer(ctr); err != nil {
				log.Printf("failed to terminate container: %s", err)
			}
		}
	}()

	// The lower level: one cluster per availability zone. Its vminsert and
	// vmselect nodes also accept connections from the top-level nodes, on
	// the ports of vmstorage.
	zones := []string{"az1", "az2"}
	var (
		storages []*vmstorage.Container
		selects  []*vmselect.Container
	)
	for _, zone := range zones {
		storage, err := vmstorage.Run(ctx, "victoriametrics/vmstorage:v1.158.0-cluster",
			network.WithNetwork([]string{zone + "-vmstorage"}, nw),
		)
		containers = append(containers, storage)
		if err != nil {
			log.Printf("failed to start vmstorage container: %s", err)
			return
		}
		storages = append(storages, storage)

		insert, err := vminsert.Run(ctx, "victoriametrics/vminsert:v1.158.0-cluster",
			network.WithNetwork([]string{zone + "-vminsert"}, nw),
			vminsert.WithStorageNodes(zone+"-vmstorage:8400"),
			vminsert.WithClusterNativeListenAddr(":8400"),
		)
		containers = append(containers, insert)
		if err != nil {
			log.Printf("failed to start vminsert container: %s", err)
			return
		}

		sel, err := vmselect.Run(ctx, "victoriametrics/vmselect:v1.158.0-cluster",
			network.WithNetwork([]string{zone + "-vmselect"}, nw),
			vmselect.WithStorageNodes(zone+"-vmstorage:8401"),
			vmselect.WithClusterNativeListenAddr(":8401"),
		)
		containers = append(containers, sel)
		if err != nil {
			log.Printf("failed to start vmselect container: %s", err)
			return
		}
		selects = append(selects, sel)
	}

	// The top level: vminsert replicates every sample to both zones, and
	// vmselect queries both zones and deduplicates the copies.
	topInsert, err := vminsert.Run(ctx, "victoriametrics/vminsert:v1.158.0-cluster",
		network.WithNetwork([]string{"vminsert"}, nw),
		vminsert.WithStorageNodes("az1-vminsert:8400", "az2-vminsert:8400"),
		vminsert.WithReplicationFactor(2),
	)
	containers = append(containers, topInsert)
	if err != nil {
		log.Printf("failed to start top-level vminsert container: %s", err)
		return
	}

	topSelect, err := vmselect.Run(ctx, "victoriametrics/vmselect:v1.158.0-cluster",
		network.WithNetwork([]string{"vmselect"}, nw),
		vmselect.WithStorageNodes("az1-vmselect:8401", "az2-vmselect:8401"),
		vmselect.WithReplicationFactor(2),
		vmselect.WithDedupMinScrapeInterval(time.Millisecond),
	)
	containers = append(containers, topSelect)
	if err != nil {
		log.Printf("failed to start top-level vmselect container: %s", err)
		return
	}
	// }

	// multiLevelInsertAndSelect {
	// Ingest a sample through the top-level vminsert.
	insertURL, err := topInsert.InsertURL(ctx, "0")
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

	// The sample reaches the storage nodes asynchronously, so flush them and
	// query every zone, and then the top level, until the sample shows up.
	query := func(sel *vmselect.Container) (string, error) {
		pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		selectURL, err := sel.SelectURL(pollCtx, "0")
		if err != nil {
			return "", err
		}

		queryURL := selectURL + "/api/v1/query?" + url.Values{
			"query":          {"temperature"},
			"latency_offset": {"1ms"},
		}.Encode()
		for {
			for _, storage := range storages {
				if err := storage.ForceFlush(pollCtx); err != nil {
					return "", err
				}
			}

			value, err := vmtest.QueryValue(pollCtx, queryURL)
			if err != nil || value != "" {
				return value, err
			}

			select {
			case <-pollCtx.Done():
				return "", pollCtx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}

	for i, sel := range selects {
		value, err := query(sel)
		if err != nil {
			log.Printf("failed to query %s: %s", zones[i], err)
			return
		}
		fmt.Println(zones[i], value)
	}

	value, err := query(topSelect)
	if err != nil {
		log.Printf("failed to query the top level: %s", err)
		return
	}
	fmt.Println("top", value)
	// }

	// Output:
	// az1 21.5
	// az2 21.5
	// top 21.5
}
