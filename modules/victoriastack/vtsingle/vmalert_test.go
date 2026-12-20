package vtsingle_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func TestWithVMAlertProxyURL(t *testing.T) {
	nw := vmtest.NewNetwork(t)
	vmtest.RunVMAlert(t, nw)

	ctr, err := vtsingle.Run(context.Background(), testImage,
		network.WithNetwork([]string{"vtsingle"}, nw),
		vtsingle.WithVMAlertProxyURL(vmtest.VMAlertURL),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	vmtest.RequireVMAlertProxied(t, vmtest.URL(t, ctr.HTTPEndpoint), "/select/vmalert/api/v1/rules")
}
