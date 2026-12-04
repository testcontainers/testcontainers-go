package vmcluster_test

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmcluster"
)

func TestRun_frontendNodes(t *testing.T) {
	ctx := context.Background()
	c := runCluster(t,
		vmcluster.WithStorageNodes(2),
		vmcluster.WithInsertNodes(2),
		vmcluster.WithSelectNodes(3),
	)

	storages := c.VMStorages()
	inserts := c.VMInserts()
	selects := c.VMSelects()
	require.Len(t, storages, 2)
	require.Len(t, inserts, 2)
	require.Len(t, selects, 3)
	require.Same(t, inserts[0], c.VMInsert())
	require.Same(t, selects[0], c.VMSelect())

	t.Run("aliases", func(t *testing.T) {
		// Every node has its numbered alias, and the vminsert and vmselect
		// nodes also have the alias of their role.
		aliases := func(node testcontainers.Container) []string {
			byNetwork, err := node.NetworkAliases(ctx)
			require.NoError(t, err)

			return byNetwork[c.Network().Name]
		}

		for i, node := range storages {
			require.Contains(t, aliases(node), fmt.Sprintf("vmstorage-%d", i))
		}
		for i, node := range inserts {
			require.Subset(t, aliases(node), []string{fmt.Sprintf("vminsert-%d", i), "vminsert"})
		}
		for i, node := range selects {
			require.Subset(t, aliases(node), []string{fmt.Sprintf("vmselect-%d", i), "vmselect"})
		}
	})

	t.Run("insert-and-select", func(t *testing.T) {
		// A series written through each vminsert node: every vmselect node
		// returns all of them.
		want := make([]string, len(inserts))
		for i, node := range inserts {
			want[i] = strconv.Itoa(i)
			insertURL := vmtest.PortEndpoint(t, node, vminsertHTTPPort) + "/insert/0/prometheus"
			vmtest.ImportPrometheus(t, insertURL, fmt.Sprintf("frontend_nodes_test{insert=\"%d\"} 1", i))
		}

		for i, node := range selects {
			selectURL := vmtest.PortEndpoint(t, node, vmselectHTTPPort) + "/select/0/prometheus"

			vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
				var got []string
				for _, s := range vmtest.Query(collect, selectURL, "frontend_nodes_test", fresh) {
					got = append(got, s.Metric["insert"])
				}
				require.ElementsMatchf(collect, want, got, "series returned by vmselect-%d", i)
			})
		}
	})

	t.Run("internal-urls", func(t *testing.T) {
		// The internal URLs work from a container attached to the network of
		// the cluster: here wget runs inside a vmstorage container.
		wget := func(t vmtest.TestingT, args ...string) string {
			code, reader, err := storages[0].Exec(ctx, append([]string{"wget", "-qO-"}, args...), tcexec.Multiplexed())
			require.NoError(t, err)
			out, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Zero(t, code, string(out))

			return string(out)
		}

		wget(t, "--post-data=internal_urls_test 1", c.InternalInsertURL("0")+"/api/v1/import/prometheus")

		vmtest.FlushUntil(t, c, func(collect *assert.CollectT) {
			response := wget(collect, c.InternalSelectURL("0")+"/api/v1/query?query=internal_urls_test&latency_offset=1ms")
			require.Contains(collect, response, `"__name__":"internal_urls_test"`)
		})
	})
}
