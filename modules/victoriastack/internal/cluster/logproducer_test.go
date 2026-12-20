package cluster

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
)

func TestDetachLogProducerUnexpectedHooks(t *testing.T) {
	var node Node
	var req testcontainers.ContainerRequest
	require.ErrorContains(t, node.detachLogProducer(t.Context(), req), "expected one combined lifecycle hook group, got 0")

	req.LifecycleHooks = []testcontainers.ContainerLifecycleHooks{{}, {}}
	require.ErrorContains(t, node.detachLogProducer(t.Context(), req), "expected one combined lifecycle hook group, got 2")

	req.LifecycleHooks = []testcontainers.ContainerLifecycleHooks{{PostStarts: []testcontainers.ContainerHook{nil}}}
	require.ErrorContains(t, node.detachLogProducer(t.Context(), req), "expected at least two post-start hooks, got 1")
}
