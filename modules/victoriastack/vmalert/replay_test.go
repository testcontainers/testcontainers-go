package vmalert

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// configuredRequest applies the customizers in the same order as Run.
func configuredRequest(t *testing.T, opts ...testcontainers.ContainerCustomizer) testcontainers.GenericContainerRequest {
	t.Helper()

	var req testcontainers.GenericContainerRequest
	for _, opt := range moduleOptions(opts...) {
		require.NoError(t, opt.Customize(&req))
	}
	return req
}

func TestReplayWait(t *testing.T) {
	from := time.Now().Add(-time.Hour)
	datasource := "-datasource.url=http://vm:8428"
	writer := "-remoteWrite.url=http://vm:8428"
	env := testcontainers.WithEnv(map[string]string{"VM_replay_timeFrom": from.Format(time.RFC3339)})
	enableEnv := testcontainers.WithCmdArgs("-envflag.enable", "-envflag.prefix=VM_")

	tests := []struct {
		name   string
		opts   []testcontainers.ContainerCustomizer
		replay bool
	}{
		{"option", []testcontainers.ContainerCustomizer{WithReplay(from, time.Time{})}, true},
		{"replaced-command", []testcontainers.ContainerCustomizer{WithReplay(from, time.Time{}), testcontainers.WithCmd(datasource)}, false},
		{"raw-flag", []testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs("-replay.timeFrom", from.Format(time.RFC3339))}, true},
		{"environment", []testcontainers.ContainerCustomizer{env, enableEnv}, true},
		{"explicit-empty-overrides-environment", []testcontainers.ContainerCustomizer{env, enableEnv, testcontainers.WithCmdArgs("-replay.timeFrom=")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]testcontainers.ContainerCustomizer{testcontainers.WithCmdArgs(datasource, writer)}, tt.opts...)
			req := configuredRequest(t, opts...)
			if !tt.replay {
				require.Contains(t, fmt.Sprint(modeWait(&req)), "/health")
				return
			}

			target := &exitedTarget{}
			require.NoError(t, modeWait(&req).WaitUntilReady(context.Background(), target))
			require.True(t, target.stateRead)
			require.False(t, target.hasDeadline)
		})
	}
}

// A dry run takes precedence over replay in vmalert and requires only rules.
func TestDryRunWithReplay(t *testing.T) {
	req := configuredRequest(t,
		WithReplay(time.Now().Add(-time.Hour), time.Time{}),
		testcontainers.WithCmdArgs("-envflag.enable", "-rule=rules.yml"),
		testcontainers.WithEnv(map[string]string{"dryRun": "true"}),
	)
	target := &exitedTarget{}
	require.NoError(t, modeWait(&req).WaitUntilReady(context.Background(), target))
	require.True(t, target.hasDeadline)
}

func TestReplayWithCustomWait(t *testing.T) {
	replay := WithReplay(time.Now().Add(-time.Hour), time.Time{})
	called := false
	custom := wait.ForNop(func(context.Context, wait.StrategyTarget) error {
		called = true
		return nil
	})
	replace := testcontainers.WithWaitStrategy(custom)
	add := testcontainers.WithAdditionalWaitStrategy(custom)
	for _, tt := range []struct {
		name       string
		opts       []testcontainers.ContainerCustomizer
		wantReplay bool
	}{
		{"replace-before-replay", []testcontainers.ContainerCustomizer{replace, replay}, false},
		{"replace-after-replay", []testcontainers.ContainerCustomizer{replay, replace}, false},
		{"append", []testcontainers.ContainerCustomizer{replay, add}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called = false
			opts := append([]testcontainers.ContainerCustomizer{WithDatasourceURL("http://vm:8428"), WithRemoteWriteURL("http://vm:8428")}, tt.opts...)
			req := configuredRequest(t, opts...)
			target := &exitedTarget{cmd: req.Cmd}
			require.NoError(t, req.WaitingFor.WaitUntilReady(context.Background(), target))
			require.True(t, called)
			require.Equal(t, tt.wantReplay, target.stateRead)
		})
	}
}

// exitedTarget is the target of a wait strategy whose container has exited
// with the code 0. It records whether the context of the wait has a
// deadline.
type exitedTarget struct {
	wait.StrategyTarget

	cmd         []string
	stateRead   bool
	hasDeadline bool
}

func (t *exitedTarget) Inspect(context.Context) (*container.InspectResponse, error) {
	return &container.InspectResponse{Args: t.cmd, Config: &container.Config{Cmd: t.cmd}}, nil
}

func (t *exitedTarget) State(ctx context.Context) (*container.State, error) {
	t.stateRead = true
	if _, ok := ctx.Deadline(); ok {
		t.hasDeadline = true
	}

	return &container.State{Status: container.StateExited}, nil
}
