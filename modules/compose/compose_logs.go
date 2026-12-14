package compose

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"github.com/testcontainers/testcontainers-go"
)

// Log is container output annotated with its Compose service and container name.
// Content is a chunk of output and need not contain a complete line.
type Log struct {
	testcontainers.Log
	Service   string
	Container string
}

// LogConsumer receives output from Compose service containers.
// Accept calls are serialized across containers. Implementations must return
// promptly and must not call methods on the same DockerCompose from Accept.
type LogConsumer interface {
	Accept(Log)
}

// WithLogConsumers forwards service stdout and stderr to consumers, starting
// before containers are started. For TTY containers all output is stdout.
// Streaming continues after Up returns, until its context is canceled, Down or
// Close is called, Up fails, the next Up begins, or the container exits. Existing output
// is replayed when attaching to a reused container. Containers restarted or
// created outside this Up call are not reattached automatically.
func WithLogConsumers(consumers ...LogConsumer) StackUpOption {
	return stackUpOptionFunc(func(o *stackUpOptions) {
		o.LogConsumers = append(o.LogConsumers, consumers...)
	})
}

type composeLogStreams struct {
	cancel context.CancelFunc
	done   sync.WaitGroup
}

func (s *composeLogStreams) stop() {
	s.cancel()
	s.done.Wait()
}

func (d *DockerCompose) stopLogStreams() {
	if d.logStreams != nil {
		d.logStreams.stop()
		d.logStreams = nil
	}
}

func (d *DockerCompose) attachLogs(ctx context.Context, consumers []LogConsumer) (_ *composeLogStreams, err error) {
	ctx, cancel := context.WithCancel(ctx)
	streams := &composeLogStreams{cancel: cancel}
	defer func() {
		if err != nil {
			streams.stop()
		}
	}()
	result, err := d.dockerClient.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: make(client.Filters).Add("label", api.ProjectLabel+"="+d.name).Add("label", api.OneoffLabel+"=False"),
	})
	if err != nil {
		return nil, fmt.Errorf("list log containers: %w", err)
	}
	var mu sync.Mutex
	for _, ctr := range result.Items {
		service := ctr.Labels[api.ServiceLabel]
		if _, ok := d.project.Services[service]; !ok {
			continue
		}
		inspected, err := d.dockerClient.ContainerInspect(ctx, ctr.ID, client.ContainerInspectOptions{})
		if err != nil {
			return nil, fmt.Errorf("inspect log container %s: %w", ctr.ID, err)
		}
		attached, err := d.dockerClient.ContainerAttach(ctx, ctr.ID, client.ContainerAttachOptions{
			Stream: true, Stdout: true, Stderr: true, Logs: true,
		})
		if err != nil {
			return nil, fmt.Errorf("attach log container %s: %w", ctr.ID, err)
		}
		stopClose := context.AfterFunc(ctx, attached.Close)
		name := strings.TrimPrefix(inspected.Container.Name, "/")
		stdout := &composeLogWriter{mu: &mu, consumers: consumers, service: service, container: name, logType: testcontainers.StdoutLog}
		stderr := &composeLogWriter{mu: &mu, consumers: consumers, service: service, container: name, logType: testcontainers.StderrLog}
		streams.done.Go(func() {
			defer attached.Close()
			defer stopClose()
			var err error
			if inspected.Container.Config.Tty {
				_, err = io.Copy(stdout, attached.Reader)
			} else {
				_, err = stdcopy.StdCopy(stdout, stderr, attached.Reader)
			}
			if err != nil && ctx.Err() == nil {
				d.logger.Printf("compose logs for %s: %v", name, err)
			}
		})
	}
	return streams, nil
}

type composeLogWriter struct {
	mu                          *sync.Mutex
	consumers                   []LogConsumer
	service, container, logType string
}

func (w *composeLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, consumer := range w.consumers {
		consumer.Accept(Log{
			Log:     testcontainers.Log{LogType: w.logType, Content: append([]byte(nil), p...)},
			Service: w.service, Container: w.container,
		})
	}
	return len(p), nil
}
