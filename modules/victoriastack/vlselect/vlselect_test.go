package vlselect_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	testImage = "victoriametrics/victoria-logs:v1.55.0"

	// storageNode is the address of the vlstorage node that runStorage
	// starts.
	storageNode = "vlstorage-0:9428"

	// unreachableStorageNode is a storage node address that cannot be
	// resolved.
	unreachableStorageNode = "vlstorage-unreachable:9428"
)

// runStorage starts a vlstorage node on a new network, with the network alias
// "vlstorage-0", and returns both.
func runStorage(t *testing.T) (*testcontainers.DockerNetwork, *vlstorage.Container) {
	t.Helper()

	nw := vmtest.NewNetwork(t)

	storage, err := vlstorage.Run(context.Background(), testImage, network.WithNetwork([]string{"vlstorage-0"}, nw))
	testcontainers.CleanupContainer(t, storage)
	require.NoError(t, err)

	return nw, storage
}

func TestRun_missingStorageNode(t *testing.T) {
	const required = "storage node is required: use WithStorageNodes"

	tests := []struct {
		name    string
		opts    []testcontainers.ContainerCustomizer
		wantErr string
	}{
		{name: "no-options", wantErr: required},
		{
			name: "replaced-by-cmd",
			opts: []testcontainers.ContainerCustomizer{
				vlselect.WithStorageNodes(storageNode),
				testcontainers.WithCmd("-insert.disable"),
			},
			wantErr: required,
		},
		{
			// VictoriaLogs ignores the variable without "-envflag.enable".
			name: "env-without-envflag",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithEnv(map[string]string{"storageNode": storageNode}),
			},
			wantErr: required,
		},
		{
			name: "empty-item",
			opts: []testcontainers.ContainerCustomizer{
				testcontainers.WithCmdArgs("-storageNode=" + storageNode + ","),
			},
			wantErr: "storage node address must not be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr, err := vlselect.Run(context.Background(), testImage, tt.opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.ErrorContains(t, err, "run vlselect")
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, ctr)
		})
	}
}

func TestRun_invalidOptions(t *testing.T) {
	ctr, err := vlselect.Run(context.Background(), testImage, vlselect.WithStorageNodes("http://vlstorage-0:9428"))
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vlselect")
	require.ErrorContains(t, err, `storage node address must be host:port without a URL scheme`)
	require.Nil(t, ctr)
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	nw, storage := runStorage(t)

	ctr, err := vlselect.Run(ctx, testImage,
		network.WithNetwork([]string{"vlselect"}, nw),
		vlselect.WithStorageNodes(storageNode),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	state, err := ctr.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)

	endpoint, err := ctr.HTTPEndpoint(ctx)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(endpoint, "http://"), endpoint)

	require.Equal(t, map[string]string{
		"-storageNode":    storageNode,
		"-insert.disable": "true",
	}, vmtest.Flags(t, endpoint))

	// The node does not accept logs.
	status, body := vmtest.Do(t, http.MethodPost, endpoint+"/insert/jsonline",
		vmtest.WithBody("application/stream+json", `{"_msg":"rejected"}`+"\n"))
	require.Equal(t, http.StatusBadRequest, status)
	require.Contains(t, body, "-insert.disable")

	// The node returns the logs of the storage node.
	vmtest.IngestLogs(t, vmtest.URL(t, storage.HTTPEndpoint)+"/insert/jsonline",
		[]vmtest.LogEntry{{Msg: "stored", App: "tc-vlselect"}})

	vmtest.FlushUntil(t, storage, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, endpoint, "app:=tc-vlselect"))
	})
}

func TestRun_unreachableStorageNode(t *testing.T) {
	// vlselect reports healthy, but its LogsQL probe fails with 502 while the
	// storage node is unreachable, so Run waits until the context is done.
	// The context is canceled 10s after the container is created, so that
	// the time spent before, e.g. on pulling the image, does not count.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cancelAfterCreate := testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PostCreates: []testcontainers.ContainerHook{
			func(context.Context, testcontainers.Container) error {
				timer := time.AfterFunc(10*time.Second, cancel)
				t.Cleanup(func() { timer.Stop() })

				return nil
			},
		},
	})

	ctr, err := vlselect.Run(ctx, testImage, vlselect.WithStorageNodes(unreachableStorageNode), cancelAfterCreate)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vlselect")
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, ctr)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))

	status, _ := vmtest.Do(t, http.MethodGet, endpoint+"/select/logsql/query?query=*&limit=1")
	require.Equal(t, http.StatusBadGateway, status)
}

func TestRun_storageNodeWithoutOption(t *testing.T) {
	nw, _ := runStorage(t)

	tests := []struct {
		name string
		opts []testcontainers.ContainerCustomizer
	}{
		{name: "cmd-args", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithCmdArgs("-storageNode=" + storageNode),
		}},
		{name: "env", opts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{"storageNode": storageNode}),
			testcontainers.WithCmdArgs("-envflag.enable"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]testcontainers.ContainerCustomizer{network.WithNetwork([]string{"vlselect-" + tt.name}, nw)}, tt.opts...)
			ctr, err := vlselect.Run(context.Background(), testImage, opts...)
			testcontainers.CleanupContainer(t, ctr)
			require.NoError(t, err)

			require.Equal(t, storageNode, vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-storageNode"])
		})
	}
}

func TestRun_insertDisableOverridden(t *testing.T) {
	nw, _ := runStorage(t)

	// Run adds "-insert.disable" before the user flags, so the user value
	// wins: the node accepts logs too, and forwards them to the storage node.
	ctr, err := vlselect.Run(context.Background(), testImage,
		network.WithNetwork([]string{"vlselect"}, nw),
		vlselect.WithStorageNodes(storageNode),
		testcontainers.WithCmdArgs("-insert.disable=false"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	endpoint := vmtest.URL(t, ctr.HTTPEndpoint)
	vmtest.IngestLogs(t, endpoint+"/insert/jsonline", []vmtest.LogEntry{{Msg: "both roles", App: "tc-both-roles"}})

	// The logs become searchable within a few seconds without a flush.
	vmtest.Eventually(t, func(collect *assert.CollectT) {
		require.Equal(collect, 1, vmtest.LogsQLCount(collect, endpoint, "app:=tc-both-roles"))
	})
}
