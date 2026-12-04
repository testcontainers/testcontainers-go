package vtcluster_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vtcluster"
)

func TestRun_frontendNodes(t *testing.T) {
	c := runCluster(t,
		vtcluster.WithStorageNodes(2),
		vtcluster.WithInsertNodes(2),
		vtcluster.WithSelectNodes(3),
	)

	inserts := c.VTInserts()
	selects := c.VTSelects()
	require.Len(t, inserts, 2)
	require.Len(t, selects, 3)
	require.Same(t, inserts[0], c.VTInsert())
	require.Same(t, selects[0], c.VTSelect())

	t.Run("aliases", func(t *testing.T) {
		nw := c.Network().Name
		for role, nodes := range map[string][]testcontainers.Container{"vtinsert": inserts, "vtselect": selects} {
			for i, node := range nodes {
				aliases, err := node.NetworkAliases(context.Background())
				require.NoError(t, err)
				require.Contains(t, aliases[nw], fmt.Sprintf("%s-%d", role, i))
				require.Contains(t, aliases[nw], role)
			}
		}
	})

	t.Run("insert-flush-and-select", func(t *testing.T) {
		// The spans ingested through any vtinsert node are searchable through
		// every vtselect node.
		traceID := vmtest.NewTraceID()
		for i, node := range inserts {
			vmtest.IngestSpans(t, vmtest.PortEndpoint(t, node, httpPort)+"/insert/opentelemetry/v1/traces", []vmtest.Span{
				{TraceID: traceID, SpanID: vmtest.NewSpanID(), Service: "tc-frontend-nodes", Name: fmt.Sprintf("insert-%d", i)},
			})
		}

		selectEndpoints := make([]string, len(selects))
		for i, node := range selects {
			selectEndpoints[i] = vmtest.PortEndpoint(t, node, httpPort)
		}

		// One flush is usually enough. The retry covers the spans that a
		// vtinsert node was already sending when it was asked to flush.
		vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
			for i, endpoint := range selectEndpoints {
				count := vmtest.LogsQLCount(collect, endpoint, "trace_id:="+traceID, withoutLatencyOffset)
				require.Equalf(collect, len(inserts), count, "vtselect-%d", i)
			}
		})
	})
}
