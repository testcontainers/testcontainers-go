package vmselect_test

import (
	"testing"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
)

func TestWithVMAlertProxyURL(t *testing.T) {
	c := runCluster(t, vmselect.WithVMAlertProxyURL(vmtest.VMAlertURL))
	// vmselect proxies each request, so vmalert can start after it.
	vmtest.RunVMAlert(t, c.network)

	vmtest.RequireVMAlertProxied(t, vmtest.URL(t, c.sel.HTTPEndpoint), "/select/0/prometheus/api/v1/rules")
}
