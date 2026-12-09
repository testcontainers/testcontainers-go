package vmcluster_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmcluster"
)

func TestWithVMAlertProxyURL(t *testing.T) {
	c := runCluster(t,
		vmcluster.WithSelectNodes(2),
		vmcluster.WithVMAlertProxyURL(vmtest.VMAlertURL),
	)
	// vmalert starts after the cluster, on its network: vmselect connects to
	// it only when it forwards a request.
	vmtest.RunVMAlert(t, c.Network())

	// Every vmselect node forwards the rules API to vmalert.
	for _, node := range c.VMSelects() {
		vmtest.RequireVMAlertProxied(t, vmtest.PortEndpoint(t, node, vmselectHTTPPort), "/select/0/prometheus/api/v1/rules")
	}
}

func TestWithVMAlertProxyURL_invalid(t *testing.T) {
	c, err := vmcluster.Run(context.Background(), vmstorageImage, vminsertImage, vmselectImage, vmcluster.WithVMAlertProxyURL("vmalert:8880"))
	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
	require.EqualError(t, err, `run vmcluster: invalid vmalert proxy URL: must be an absolute http or https URL`)
	require.Nil(t, c)
}
