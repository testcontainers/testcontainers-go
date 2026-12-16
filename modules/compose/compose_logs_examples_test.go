package compose_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/testcontainers/testcontainers-go/modules/compose"
)

// composeLogConsumerExample {
type serviceLogConsumer struct{}

func (serviceLogConsumer) Accept(l compose.Log) {
	fmt.Printf("[%s/%s %s] %s", l.Service, l.Container, l.LogType, l.Content)
}

func ExampleWithLogConsumers() {
	ctx := context.Background()
	stack, err := compose.NewDockerComposeWith(compose.WithStackReaders(strings.NewReader(`services:
  app:
    image: alpine:3.20
    command: [sh, -c, 'echo starting; sleep 60']
`)))
	if err != nil {
		panic(err)
	}
	defer func() { _ = stack.Close() }()
	defer func() { _ = stack.Down(ctx, compose.RemoveOrphans(true), compose.RemoveVolumes(true)) }()

	// Register before Up so startup failures also have container diagnostics.
	err = stack.Up(ctx, compose.WithLogConsumers(serviceLogConsumer{}), compose.Wait(true))
	if err != nil {
		panic(err)
	}
}

// }
