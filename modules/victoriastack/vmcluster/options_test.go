package vmcluster

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmselect"
)

// roleCmds holds the command of the nodes of each role.
type roleCmds struct {
	vmstorage, vminsert, vmselect []string
}

// buildCmds returns the commands that a cluster configured with opts gives to
// its nodes. It applies the customizers of every node to an empty request, as
// the start of the node does, and creates nothing. All the nodes of a role
// must get the same command.
func buildCmds(t *testing.T, opts ...Option) roleCmds {
	t.Helper()

	settings := defaultOptions()
	for _, opt := range opts {
		require.NoError(t, opt(&settings))
	}
	require.NoError(t, settings.validate())

	cmd := func(comps []cluster.Component) []string {
		var first []string
		for i, comp := range comps {
			var req testcontainers.GenericContainerRequest
			for _, customizer := range comp.Customizers {
				require.NoError(t, customizer.Customize(&req))
			}

			if i == 0 {
				first = req.Cmd
			}
			require.Equal(t, first, req.Cmd, comp.Alias)
		}

		return first
	}

	spec := clusterSpec("vmstorage", "vminsert", "vmselect", &settings)

	return roleCmds{
		vmstorage: cmd(spec.Storages),
		vminsert:  cmd(spec.Inserts),
		vmselect:  cmd(spec.Selects),
	}
}

func Test_clusterSpec(t *testing.T) {
	tests := []struct {
		name string
		opts []Option
		want roleCmds
	}{
		{
			name: "defaults",
			want: roleCmds{
				vminsert: []string{"-storageNode=vmstorage-0:8400"},
				vmselect: []string{"-storageNode=vmstorage-0:8401"},
			},
		},
		{
			name: "several-nodes",
			opts: []Option{WithStorageNodes(3), WithInsertNodes(2), WithSelectNodes(2)},
			want: roleCmds{
				vminsert: []string{"-storageNode=vmstorage-0:8400,vmstorage-1:8400,vmstorage-2:8400"},
				vmselect: []string{"-storageNode=vmstorage-0:8401,vmstorage-1:8401,vmstorage-2:8401"},
			},
		},
		{
			name: "explicit-single-copy",
			opts: []Option{WithReplicationFactor(2), WithReplicationFactor(1)},
			want: roleCmds{
				vminsert: []string{"-storageNode=vmstorage-0:8400", "-replicationFactor=1"},
				vmselect: []string{"-storageNode=vmstorage-0:8401", "-replicationFactor=1"},
			},
		},
		{
			name: "replication",
			opts: []Option{WithReplicationFactor(2), WithStorageNodes(2)},
			want: roleCmds{
				vminsert: []string{"-storageNode=vmstorage-0:8400,vmstorage-1:8400", "-replicationFactor=2"},
				vmselect: []string{"-storageNode=vmstorage-0:8401,vmstorage-1:8401", "-replicationFactor=2"},
			},
		},
		{
			name: "select-replication-override",
			opts: []Option{WithStorageNodes(2), WithReplicationFactor(2), WithVMSelectCustomizers(vmselect.WithReplicationFactor(1))},
			want: roleCmds{
				vminsert: []string{"-storageNode=vmstorage-0:8400,vmstorage-1:8400", "-replicationFactor=2"},
				vmselect: []string{"-storageNode=vmstorage-0:8401,vmstorage-1:8401", "-replicationFactor=1"},
			},
		},
		{
			name: "replication-and-zero-dedup-interval",
			opts: []Option{WithStorageNodes(2), WithReplicationFactor(2), WithDedupMinScrapeInterval(0)},
			want: roleCmds{
				vmstorage: []string{"-dedup.minScrapeInterval=0s"},
				vminsert:  []string{"-storageNode=vmstorage-0:8400,vmstorage-1:8400", "-replicationFactor=2"},
				vmselect:  []string{"-storageNode=vmstorage-0:8401,vmstorage-1:8401", "-replicationFactor=2", "-dedup.minScrapeInterval=0s"},
			},
		},
		{
			name: "replication-and-dedup-interval",
			opts: []Option{WithStorageNodes(2), WithReplicationFactor(2), WithDedupMinScrapeInterval(time.Minute)},
			want: roleCmds{
				vmstorage: []string{"-dedup.minScrapeInterval=1m0s"},
				vminsert:  []string{"-storageNode=vmstorage-0:8400,vmstorage-1:8400", "-replicationFactor=2"},
				vmselect:  []string{"-storageNode=vmstorage-0:8401,vmstorage-1:8401", "-replicationFactor=2", "-dedup.minScrapeInterval=1m0s"},
			},
		},
		{
			name: "dedup-interval",
			opts: []Option{WithDedupMinScrapeInterval(30 * time.Second)},
			want: roleCmds{
				vmstorage: []string{"-dedup.minScrapeInterval=30s"},
				vminsert:  []string{"-storageNode=vmstorage-0:8400"},
				vmselect:  []string{"-storageNode=vmstorage-0:8401", "-dedup.minScrapeInterval=30s"},
			},
		},
		{
			name: "flags-of-each-role",
			opts: []Option{
				WithRetentionPeriod("2d"),
				WithLatencyOffset(0),
				WithDisableCache(),
				WithDisableRerouting(),
				WithDisableReroutingOnUnavailable(),
				WithVMAlertProxyURL("http://vmalert:8880"),
			},
			want: roleCmds{
				vmstorage: []string{"-retentionPeriod=2d"},
				vminsert:  []string{"-storageNode=vmstorage-0:8400", "-disableRerouting", "-disableReroutingOnUnavailable"},
				vmselect:  []string{"-storageNode=vmstorage-0:8401", "-search.latencyOffset=0s", "-search.disableCache", "-vmalert.proxyURL=http://vmalert:8880"},
			},
		},
		{
			// The flags of the role customizers reach every node of the role.
			// They come last, also when the customizers are passed before the
			// other options.
			name: "role-customizers",
			opts: []Option{
				WithVMStorageCustomizers(testcontainers.WithCmdArgs("-retentionPeriod=3d")),
				WithVMInsertCustomizers(testcontainers.WithCmdArgs("-disableRerouting=false")),
				WithVMSelectCustomizers(testcontainers.WithCmdArgs("-search.latencyOffset=5s")),
				WithStorageNodes(2),
				WithInsertNodes(2),
				WithSelectNodes(2),
				WithRetentionPeriod("2d"),
				WithDisableRerouting(),
				WithLatencyOffset(0),
			},
			want: roleCmds{
				vmstorage: []string{"-retentionPeriod=2d", "-retentionPeriod=3d"},
				vminsert:  []string{"-storageNode=vmstorage-0:8400,vmstorage-1:8400", "-disableRerouting", "-disableRerouting=false"},
				vmselect:  []string{"-storageNode=vmstorage-0:8401,vmstorage-1:8401", "-search.latencyOffset=0s", "-search.latencyOffset=5s"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, buildCmds(t, tt.opts...))
		})
	}
}
