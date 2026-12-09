package vtstorage_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVTStorage {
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

	// The vtinsert and vtselect nodes on the same network reach this node at
	// "vtstorage-0:10428".
	storage, err := vtstorage.Run(ctx, "victoriametrics/victoria-traces:v0.13.0",
		network.WithNetwork([]string{"vtstorage-0"}, nw),
		vtstorage.WithRetentionPeriod("1d"),
		vtstorage.WithIndexFlushInterval(time.Second),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(storage); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := storage.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}
