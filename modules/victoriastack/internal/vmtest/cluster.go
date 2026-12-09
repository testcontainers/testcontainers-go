package vmtest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vminsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmstorage"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	clusterImageTag = "v1.158.0-cluster"
	vmStorageImage  = "victoriametrics/vmstorage:" + clusterImageTag
	VMInsertImage   = "victoriametrics/vminsert:" + clusterImageTag
	VMSelectImage   = "victoriametrics/vmselect:" + clusterImageTag
)

// StorageNodes are the vmstorage nodes of a test. ForceFlush flushes all of
// them, so they can be passed to [FlushUntil].
type StorageNodes []*vmstorage.Container

func (nodes StorageNodes) ForceFlush(ctx context.Context) error {
	for _, node := range nodes {
		if err := node.ForceFlush(ctx); err != nil {
			return err
		}
	}

	return nil
}

// RunVMStorage starts a vmstorage node with the given network alias.
func RunVMStorage(tb testing.TB, nw *testcontainers.DockerNetwork, alias string) *vmstorage.Container {
	tb.Helper()

	ctr, err := vmstorage.Run(context.Background(), vmStorageImage, network.WithNetwork([]string{alias}, nw))
	testcontainers.CleanupContainer(tb, ctr)
	require.NoError(tb, err)

	return ctr
}

// RunVMInsert starts a vminsert node with the given network alias.
func RunVMInsert(tb testing.TB, nw *testcontainers.DockerNetwork, alias string, opts ...testcontainers.ContainerCustomizer) *vminsert.Container {
	tb.Helper()

	ctr, err := vminsert.Run(context.Background(), VMInsertImage, append([]testcontainers.ContainerCustomizer{
		network.WithNetwork([]string{alias}, nw),
	}, opts...)...)
	testcontainers.CleanupContainer(tb, ctr)
	require.NoError(tb, err)

	return ctr
}

// RunVMSelect starts a vmselect node with the given network alias.
func RunVMSelect(tb testing.TB, nw *testcontainers.DockerNetwork, alias string, opts ...testcontainers.ContainerCustomizer) *vmselect.Container {
	tb.Helper()

	ctr, err := vmselect.Run(context.Background(), VMSelectImage, append([]testcontainers.ContainerCustomizer{
		network.WithNetwork([]string{alias}, nw),
	}, opts...)...)
	testcontainers.CleanupContainer(tb, ctr)
	require.NoError(tb, err)

	return ctr
}
