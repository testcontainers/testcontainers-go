package vlcluster_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlcluster"
)

func TestWithVMAlertProxyURL(t *testing.T) {
	c := runCluster(t,
		vlcluster.WithSelectNodes(2),
		vlcluster.WithVMAlertProxyURL(vmtest.VMAlertURL),
	)
	// vlselect forwards a request when it receives it, so vmalert can start
	// after the cluster.
	vmtest.RunVMAlert(t, c.Network())

	// Every vlselect node forwards the vmalert API, and the other nodes do not
	// get the flag.
	for _, node := range c.VLSelects() {
		vmtest.RequireVMAlertProxied(t, vmtest.PortEndpoint(t, node, httpPort), "/select/vmalert/api/v1/rules")
	}

	for _, node := range slices.Concat(c.VLStorages(), c.VLInserts()) {
		require.NotContains(t, flags(t, node), "-vmalert.proxyURL")
	}
}

func TestWithVMAlertProxyURL_invalid(t *testing.T) {
	c, err := vlcluster.Run(context.Background(), testImage, vlcluster.WithVMAlertProxyURL("vmalert:8880"))
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.ErrorContains(t, err, "run vlcluster: invalid vmalert proxy URL")
	require.Nil(t, c)
}
