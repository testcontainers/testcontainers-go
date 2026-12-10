package vtcluster_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtcluster"
)

func TestWithVMAlertProxyURL(t *testing.T) {
	c := runCluster(t,
		vtcluster.WithSelectNodes(2),
		vtcluster.WithVMAlertProxyURL(vmtest.VMAlertURL),
	)
	// vtselect forwards a request when it receives it, so vmalert can start
	// after the cluster.
	vmtest.RunVMAlert(t, c.Network())

	// Every vtselect node forwards the vmalert API, and the other nodes do not
	// get the flag.
	for _, node := range c.VTSelects() {
		vmtest.RequireVMAlertProxied(t, vmtest.PortEndpoint(t, node, httpPort), "/select/vmalert/api/v1/rules")
	}

	for _, node := range slices.Concat(c.VTStorages(), c.VTInserts()) {
		require.NotContains(t, flags(t, node), "-vmalert.proxyURL")
	}
}

func TestWithVMAlertProxyURL_invalid(t *testing.T) {
	c, err := vtcluster.Run(context.Background(), testImage, vtcluster.WithVMAlertProxyURL("vmalert:8880"))
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.ErrorContains(t, err, "run vtcluster: invalid vmalert proxy URL")
	require.Nil(t, c)
}
