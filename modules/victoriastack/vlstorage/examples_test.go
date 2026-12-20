package vlstorage_test

import (
	"context"
	"fmt"
	"log"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVLStorage {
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

	// The vlinsert and vlselect nodes on the same network reach this node at
	// "vlstorage-0:9428".
	storage, err := vlstorage.Run(ctx, "victoriametrics/victoria-logs:v1.55.0",
		network.WithNetwork([]string{"vlstorage-0"}, nw),
		vlstorage.WithRetentionPeriod("1d"),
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
