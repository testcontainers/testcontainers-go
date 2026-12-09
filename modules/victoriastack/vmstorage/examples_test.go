package vmstorage_test

import (
	"context"
	"fmt"
	"log"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVMStorage {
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

	// vminsert and vmselect nodes on the same network reach this node at
	// "vmstorage-0:8400" and "vmstorage-0:8401".
	vmstorageContainer, err := vmstorage.Run(ctx, "victoriametrics/vmstorage:v1.158.0-cluster",
		network.WithNetwork([]string{"vmstorage-0"}, nw),
		vmstorage.WithRetentionPeriod("1d"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmstorageContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vmstorageContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// vmstorageForceFlush {
	// Make the samples that vmstorage has received searchable. vminsert sends
	// them in the background, so a test calls ForceFlush together with its
	// query in a retry loop, until the data appears.
	if err := vmstorageContainer.ForceFlush(ctx); err != nil {
		log.Printf("failed to flush data: %s", err)
		return
	}
	// }

	fmt.Println("flushed")

	// Output:
	// true
	// flushed
}
