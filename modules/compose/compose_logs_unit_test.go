package compose

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/testcontainers/testcontainers-go/log"
)

type logAttachClient struct {
	client.APIClient
	items  []container.Summary
	attach func(string) (client.ContainerAttachResult, error)
}

func (c *logAttachClient) ContainerList(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
	return client.ContainerListResult{Items: c.items}, nil
}

func (c *logAttachClient) ContainerInspect(_ context.Context, id string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	return client.ContainerInspectResult{Container: container.InspectResponse{
		ID: id, Name: "/stack-" + id,
		Config: &container.Config{},
	}}, nil
}

func (c *logAttachClient) ContainerAttach(_ context.Context, id string, _ client.ContainerAttachOptions) (client.ContainerAttachResult, error) {
	return c.attach(id)
}

func TestComposeLogAttachFailureClosesStreams(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	local, remote := net.Pipe()
	t.Cleanup(func() { _ = remote.Close() })
	sentinel := errors.New("attach failed")
	c := &logAttachClient{
		items: []container.Summary{
			{ID: "first", Labels: map[string]string{api.ServiceLabel: "app"}},
			{ID: "second", Labels: map[string]string{api.ServiceLabel: "app"}},
		},
		attach: func(id string) (client.ContainerAttachResult, error) {
			if id == "second" {
				return client.ContainerAttachResult{}, sentinel
			}
			return client.ContainerAttachResult{HijackedResponse: client.HijackedResponse{Conn: local, Reader: bufio.NewReader(local)}}, nil
		},
	}
	d := &DockerCompose{dockerClient: c, project: &types.Project{Services: types.Services{"app": {Name: "app"}}}, logger: log.TestLogger(t)}
	streams, err := d.attachLogs(t.Context(), []LogConsumer{&recordingComposeConsumer{}})
	require.ErrorIs(t, err, sentinel)
	require.Nil(t, streams)
	_ = remote.SetReadDeadline(time.Now().Add(time.Second))
	_, err = remote.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
}

func TestComposeLogCloseStopsStreams(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	ctx, cancel := context.WithCancel(t.Context())
	streams := &composeLogStreams{cancel: cancel}
	streams.done.Go(func() { <-ctx.Done() })
	d := &DockerCompose{logStreams: streams}
	require.NoError(t, d.Close())
	require.Nil(t, d.logStreams)
	require.NoError(t, d.Close())
}

func TestComposeLogAttachSelectsServiceReplicas(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	var attached []string
	c := &logAttachClient{
		items: []container.Summary{
			{ID: "app-1", Labels: map[string]string{api.ServiceLabel: "app"}},
			{ID: "unselected-1", Labels: map[string]string{api.ServiceLabel: "unselected"}},
			{ID: "app-2", Labels: map[string]string{api.ServiceLabel: "app"}},
		},
		attach: func(id string) (client.ContainerAttachResult, error) {
			attached = append(attached, id)
			local, remote := net.Pipe()
			t.Cleanup(func() { _ = remote.Close() })
			return client.ContainerAttachResult{HijackedResponse: client.HijackedResponse{Conn: local, Reader: bufio.NewReader(local)}}, nil
		},
	}
	d := &DockerCompose{dockerClient: c, project: &types.Project{Services: types.Services{"app": {Name: "app"}}}, logger: log.TestLogger(t)}
	streams, err := d.attachLogs(t.Context(), []LogConsumer{&recordingComposeConsumer{}})
	require.NoError(t, err)
	streams.stop()
	require.Equal(t, []string{"app-1", "app-2"}, attached)
}
