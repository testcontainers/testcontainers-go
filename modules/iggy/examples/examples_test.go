package examples_test

import (
	"context"
	"fmt"
	"log"

	"github.com/apache/iggy/foreign/go/client"
	iggcon "github.com/apache/iggy/foreign/go/contracts"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/iggy"
)

// Example_sendAndPoll sends a message with the Iggy Go SDK and reads it back.
func Example_sendAndPoll() {
	ctx := context.Background()

	iggyContainer, err := iggy.Run(ctx, "apache/iggy:0.10.0")
	defer func() {
		if err := testcontainers.TerminateContainer(iggyContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}

	// connectClient {
	connectionString, err := iggyContainer.ConnectionString(ctx)
	if err != nil {
		log.Printf("failed to get connection string: %s", err)
		return
	}
	tcpOptions, err := client.ParseConnectionString(connectionString)
	if err != nil {
		log.Printf("failed to parse connection string: %s", err)
		return
	}
	iggyClient, err := client.NewIggyClient(client.WithTcp(tcpOptions...))
	if err != nil {
		log.Printf("failed to create client: %s", err)
		return
	}
	defer iggyClient.Close()
	if err := iggyClient.Connect(ctx); err != nil {
		log.Printf("failed to connect: %s", err)
		return
	}
	// }

	// sendAndPoll {
	if _, err := iggyClient.CreateStream(ctx, "app", nil); err != nil {
		log.Printf("failed to create stream: %s", err)
		return
	}
	stream, err := iggcon.NewIdentifier("app")
	if err != nil {
		log.Printf("failed to create stream identifier: %s", err)
		return
	}
	partitions := uint32(1)
	if _, err := iggyClient.CreateTopic(ctx, stream, "events", &iggcon.TopicOptions{PartitionsCount: &partitions}); err != nil {
		log.Printf("failed to create topic: %s", err)
		return
	}
	topic, err := iggcon.NewIdentifier("events")
	if err != nil {
		log.Printf("failed to create topic identifier: %s", err)
		return
	}

	message, err := iggcon.NewIggyMessage([]byte("hello Iggy"))
	if err != nil {
		log.Printf("failed to create message: %s", err)
		return
	}
	if _, err := iggyClient.SendMessages(ctx, stream, topic, iggcon.PartitionId(0), []iggcon.IggyMessage{message}); err != nil {
		log.Printf("failed to send message: %s", err)
		return
	}
	polled, err := iggyClient.PollMessages(ctx, stream, topic, 0, iggcon.DefaultConsumer(), iggcon.FirstPollingStrategy(), iggcon.DefaultPollOptions())
	if err != nil {
		log.Printf("failed to poll messages: %s", err)
		return
	}
	for _, m := range polled.Messages {
		fmt.Println(string(m.Payload))
	}
	// }

	// Output:
	// hello Iggy
}
