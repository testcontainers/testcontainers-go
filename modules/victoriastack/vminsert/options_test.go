package vminsert_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vminsert"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
)

// relabelConfig holds the same rules as testdata/relabel.yml.
const relabelConfig = `- action: drop
  source_labels: [env]
  regex: dev
- target_label: relabeled
  replacement: "yes"
`

func TestWithRelabelConfig(t *testing.T) {
	nw := vmtest.NewNetwork(t)

	storage := vmtest.RunVMStorage(t, nw, "vmstorage-0")
	sel := vmtest.RunVMSelect(t, nw, "vmselect", vmselect.WithStorageNodes("vmstorage-0:8401"))

	// Each vminsert node writes to its own tenant of the shared storage node.
	tests := []struct {
		name   string
		tenant string
		opt    testcontainers.CustomizeRequestOption
	}{
		{name: "reader", tenant: "1", opt: vminsert.WithRelabelConfig(strings.NewReader(relabelConfig))},
		{name: "file", tenant: "2", opt: vminsert.WithRelabelConfigFile("testdata/relabel.yml")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctr := vmtest.RunVMInsert(t, nw, "vminsert-"+tt.name, vminsert.WithStorageNodes("vmstorage-0:8400"), tt.opt)

			require.Equal(t, "/etc/victoriametrics/relabel.yml", vmtest.Flags(t, vmtest.URL(t, ctr.HTTPEndpoint))["-relabelConfig"])

			vmtest.ImportPrometheus(t, vmtest.TenantURL(t, ctr.InsertURL, tt.tenant),
				"relabel_test{env=\"dev\"} 1\nrelabel_test{env=\"prod\"} 2\n")

			// The rules drop the "dev" series and add a label to the other
			// one.
			selectURL := vmtest.TenantURL(t, sel.SelectURL, tt.tenant)
			vmtest.FlushUntil(t, storage, func(collect *assert.CollectT) {
				series := vmtest.Export(collect, selectURL, "relabel_test")
				require.Len(collect, series, 1)
				require.Equal(collect, map[string]string{"__name__": "relabel_test", "env": "prod", "relabeled": "yes"}, series[0].Metric)
			})
		})
	}
}

func TestWithRelabelConfig_invalid(t *testing.T) {
	ctx := context.Background()

	// vminsert checks the rules at startup, before it needs its storage
	// node, so the test starts none.
	ctr, err := vminsert.Run(ctx, vmtest.VMInsertImage,
		vminsert.WithStorageNodes("vmstorage-0:8400"),
		vminsert.WithRelabelConfig(strings.NewReader("- action: bad_action\n")),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.ErrorContains(t, err, "run vminsert")
	require.ErrorContains(t, err, "container exited")
	require.NotNil(t, ctr)

	// The reason is only in the logs of the container.
	logs, err := ctr.Logs(ctx)
	require.NoError(t, err)
	defer logs.Close()

	content, err := io.ReadAll(logs)
	require.NoError(t, err)
	require.Contains(t, string(content), "unknown `action` \"bad_action\"")
}
