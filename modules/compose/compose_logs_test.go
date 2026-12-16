package compose

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

type recordingComposeConsumer struct {
	mu   sync.Mutex
	logs []Log
}

func (c *recordingComposeConsumer) Accept(l Log) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logs = append(c.logs, l)
}

func (c *recordingComposeConsumer) output(service, logType string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, l := range c.logs {
		if l.Service == service && l.LogType == logType {
			b.Write(l.Content)
		}
	}
	return b.String()
}

func TestComposeLogConsumers(t *testing.T) {
	for _, tty := range []bool{false, true} {
		t.Run(map[bool]string{false: "multiplexed", true: "tty"}[tty], func(t *testing.T) {
			config := `services:
  first:
    image: alpine:3.20
    command: [sh, -c, 'echo first-out; echo first-err >&2; sleep 120']
  second:
    image: alpine:3.20
    command: [sh, -c, 'echo second-out; sleep 120']
`
			if tty {
				config = strings.Replace(config, "  first:\n", "  first:\n    tty: true\n", 1)
			}
			stack, err := NewDockerComposeWith(WithStackReaders(strings.NewReader(config)))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, stack.Close()) })
			cleanup(t, stack)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			first, second := &recordingComposeConsumer{}, &recordingComposeConsumer{}
			require.NoError(t, stack.Up(ctx, Wait(true), WithLogConsumers(first, second)))
			errType := testcontainers.StderrLog
			if tty {
				errType = testcontainers.StdoutLog
			}
			for _, c := range []*recordingComposeConsumer{first, second} {
				require.Eventually(t, func() bool {
					return strings.Contains(c.output("first", testcontainers.StdoutLog), "first-out") &&
						strings.Contains(c.output("first", errType), "first-err") &&
						strings.Contains(c.output("second", testcontainers.StdoutLog), "second-out")
				}, 10*time.Second, 10*time.Millisecond)
				c.mu.Lock()
				for _, l := range c.logs {
					assert.Contains(t, l.Container, stack.name)
				}
				c.mu.Unlock()
			}
			container, err := stack.ServiceContainer(ctx, "first")
			require.NoError(t, err)
			_, _, err = container.Exec(ctx, []string{"sh", "-c", "echo after-up > /proc/1/fd/1"})
			require.NoError(t, err)
			require.Eventually(t, func() bool { return strings.Contains(first.output("first", testcontainers.StdoutLog), "after-up") }, 10*time.Second, 10*time.Millisecond)
			cancel()
			done := make(chan struct{})
			go func() { stack.logStreams.done.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("log streams did not stop on cancellation")
			}
		})
	}
}

func TestComposeLogConsumersWaitFailure(t *testing.T) {
	stack, err := NewDockerComposeWith(WithStackReaders(strings.NewReader(`services:
  failing:
    image: alpine:3.20
    command: [sh, -c, 'echo startup-diagnostic >&2; sleep 120']
`)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stack.Close()) })
	cleanup(t, stack)
	consumer := &recordingComposeConsumer{}
	stack.WaitForService("failing", wait.ForLog("never-ready").WithStartupTimeout(time.Second))
	err = stack.Up(t.Context(), WithLogConsumers(consumer))
	require.ErrorContains(t, err, "wait for services")
	require.Contains(t, consumer.output("failing", testcontainers.StderrLog), "startup-diagnostic")
	require.Nil(t, stack.logStreams)
}

func TestComposeLogConsumersUnhealthy(t *testing.T) {
	stack, err := NewDockerComposeWith(WithStackReaders(strings.NewReader(`services:
  unhealthy:
    image: alpine:3.20
    command: [sh, -c, 'echo health-diagnostic >&2; sleep 120']
    healthcheck:
      test: [CMD, 'false']
      interval: 1s
      timeout: 1s
      retries: 1
`)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stack.Close()) })
	cleanup(t, stack)
	consumer := &recordingComposeConsumer{}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	err = stack.Up(ctx, Wait(true), WithLogConsumers(consumer))
	require.ErrorContains(t, err, "unhealthy")
	require.Contains(t, consumer.output("unhealthy", testcontainers.StderrLog), "health-diagnostic")
	require.Nil(t, stack.logStreams)
}

func TestComposeLogConsumersRepeatedUpAndDown(t *testing.T) {
	stack, err := NewDockerComposeWith(WithStackReaders(strings.NewReader(`services:
  app:
    image: alpine:3.20
    command: [sh, -c, 'echo initial; sleep 120']
`)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stack.Close()) })
	cleanup(t, stack)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	first, second := &recordingComposeConsumer{}, &recordingComposeConsumer{}
	require.NoError(t, stack.Up(ctx, WithLogConsumers(first)))
	require.Eventually(t, func() bool { return strings.Contains(first.output("app", testcontainers.StdoutLog), "initial") }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, stack.Up(ctx, WithLogConsumers(second)))
	require.Eventually(t, func() bool { return strings.Contains(second.output("app", testcontainers.StdoutLog), "initial") }, 5*time.Second, 10*time.Millisecond)
	ctr, err := stack.ServiceContainer(ctx, "app")
	require.NoError(t, err)
	_, _, err = ctr.Exec(ctx, []string{"sh", "-c", "echo second-up > /proc/1/fd/1"})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return strings.Contains(second.output("app", testcontainers.StdoutLog), "second-up") }, 5*time.Second, 10*time.Millisecond)
	require.NotContains(t, first.output("app", testcontainers.StdoutLog), "second-up")
	require.NoError(t, stack.Down(ctx))
	require.Nil(t, stack.logStreams)
}
