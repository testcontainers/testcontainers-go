package vtselect_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtselect"
	"github.com/testcontainers/testcontainers-go/network"
)

func TestWithVMAlertProxyURL(t *testing.T) {
	nw, _ := runStorage(t)
	vmtest.RunVMAlert(t, nw)

	ctr, err := vtselect.Run(context.Background(), testImage,
		network.WithNetwork([]string{"vtselect"}, nw),
		vtselect.WithStorageNodes(storageNode),
		vtselect.WithVMAlertProxyURL(vmtest.VMAlertURL),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	vmtest.RequireVMAlertProxied(t, vmtest.URL(t, ctr.HTTPEndpoint), "/select/vmalert/api/v1/rules")
}

func TestWithVMAlertProxyURL_invalid(t *testing.T) {
	req := &testcontainers.GenericContainerRequest{}
	err := vtselect.WithVMAlertProxyURL("vmalert:8880")(req)
	require.EqualError(t, err, `invalid vmalert proxy URL: must be an absolute http or https URL`)
	require.Empty(t, req.Cmd)
}
