package vlcluster_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vlcluster"
)

func TestRun_frontendNodes(t *testing.T) {
	c := runCluster(t,
		vlcluster.WithStorageNodes(2),
		vlcluster.WithInsertNodes(2),
		vlcluster.WithSelectNodes(3),
	)

	inserts := c.VLInserts()
	selects := c.VLSelects()
	require.Len(t, inserts, 2)
	require.Len(t, selects, 3)
	require.Same(t, inserts[0], c.VLInsert())
	require.Same(t, selects[0], c.VLSelect())

	t.Run("aliases", func(t *testing.T) {
		nw := c.Network().Name
		for role, nodes := range map[string][]testcontainers.Container{"vlinsert": inserts, "vlselect": selects} {
			for i, node := range nodes {
				aliases, err := node.NetworkAliases(context.Background())
				require.NoError(t, err)
				require.Contains(t, aliases[nw], fmt.Sprintf("%s-%d", role, i))
				require.Contains(t, aliases[nw], role)
			}
		}
	})

	t.Run("insert-flush-and-select", func(t *testing.T) {
		// The logs ingested through any vlinsert node are searchable through
		// every vlselect node.
		for i, node := range inserts {
			vmtest.IngestLogs(t, vmtest.PortEndpoint(t, node, httpPort)+"/insert/jsonline", []vmtest.LogEntry{
				{Msg: "frontend-nodes", App: fmt.Sprintf("tc-insert-%d", i)},
			})
		}

		selectEndpoints := make([]string, len(selects))
		for i, node := range selects {
			selectEndpoints[i] = vmtest.PortEndpoint(t, node, httpPort)
		}

		// One flush is usually enough. The retry covers the logs that a
		// vlinsert node was already sending when it was asked to flush.
		vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
			for i, endpoint := range selectEndpoints {
				count := vmtest.LogsQLCount(collect, endpoint, "_msg:=frontend-nodes")
				require.Equalf(collect, len(inserts), count, "vlselect-%d", i)
			}
		})
	})
}
