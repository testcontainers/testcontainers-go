package cluster_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
)

func TestWithStorageNodes(t *testing.T) {
	const invalidChar = "storage node address must not contain a comma, whitespace or a quote"

	tests := []struct {
		name    string
		addrs   []string
		wantCmd []string
		wantErr string
	}{
		{name: "one", addrs: []string{"vmstorage-0:8400"}, wantCmd: []string{"-storageNode=vmstorage-0:8400"}},
		{
			name:    "several",
			addrs:   []string{"vmstorage-0:8400", "vmstorage-1:8400"},
			wantCmd: []string{"-storageNode=vmstorage-0:8400", "-storageNode=vmstorage-1:8400"},
		},
		// The brackets of an IPv6 address need no quoting.
		{name: "ipv6", addrs: []string{"[::1]:9428"}, wantCmd: []string{"-storageNode=[::1]:9428"}},
		{name: "none", wantErr: "at least one storage node address is required"},
		{name: "empty", addrs: []string{"vmstorage-0:8400", ""}, wantErr: "storage node address must not be empty"},
		{name: "blank", addrs: []string{" "}, wantErr: "storage node address must not be empty"},
		{
			name:    "url-scheme",
			addrs:   []string{"http://user:secret@vlstorage-0:9428"},
			wantErr: `storage node address must be host:port without a URL scheme`,
		},
		{name: "comma", addrs: []string{"a:8400,b:8400"}, wantErr: invalidChar},
		{name: "space", addrs: []string{"a:8400 "}, wantErr: invalidChar},
		{name: "tab", addrs: []string{"a:8400\t"}, wantErr: invalidChar},
		{name: "double-quote", addrs: []string{`"a:8400"`}, wantErr: invalidChar},
		{name: "single-quote", addrs: []string{"'a:8400'"}, wantErr: invalidChar},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req testcontainers.GenericContainerRequest

			err := cluster.WithStorageNodes(tt.addrs...)(&req)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				require.Empty(t, req.Cmd)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.wantCmd, req.Cmd)

			// The addresses are read back as they were given.
			nodes, err := cluster.StorageNodes(&req)
			require.NoError(t, err)
			require.Equal(t, tt.addrs, nodes)
		})
	}
}

func TestStorageNodes(t *testing.T) {
	const (
		required     = "storage node is required: use WithStorageNodes"
		emptyAddress = `storage node address must not be empty`
	)

	tests := []struct {
		name    string
		cmd     []string
		env     map[string]string
		want    []string
		wantErr string
	}{
		{name: "none", wantErr: required},
		{name: "one-flag", cmd: []string{"-storageNode=a:8400"}, want: []string{"a:8400"}},
		{name: "quoted-items", cmd: []string{`-storageNode="a:8400",'b:8400'`}, want: []string{"a:8400", "b:8400"}},
		{name: "quoted-empty", cmd: []string{`-storageNode=""`}, wantErr: required},
		{name: "quoted-blank-item", cmd: []string{`-storageNode=a:8400,' '`}, wantErr: emptyAddress},
		{name: "quoted-comma", cmd: []string{`-storageNode="a:8400,b:8400"`}, wantErr: "storage node address must not contain a comma, whitespace or a quote"},
		{name: "quoted-empty-env", cmd: []string{"-envflag.enable"}, env: map[string]string{"storageNode": `a:8400,""`}, wantErr: emptyAddress},
		{
			name: "array-items",
			cmd:  []string{"-storageNode=a:8400,b:8400", "--storageNode", "c:8400"},
			want: []string{"a:8400", "b:8400", "c:8400"},
		},
		{name: "empty-flag", cmd: []string{"-storageNode="}, wantErr: required},
		{name: "flag-without-value", cmd: []string{"-storageNode"}, wantErr: required},
		{name: "comma-flag", cmd: []string{"-storageNode=,"}, wantErr: required},
		{name: "blank-flag", cmd: []string{"-storageNode= "}, wantErr: required},
		{name: "trailing-comma", cmd: []string{"-storageNode=a:8400,"}, wantErr: emptyAddress},
		{name: "empty-flag-after-address", cmd: []string{"-storageNode=a:8400", "-storageNode="}, wantErr: emptyAddress},
		{
			name: "env",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"storageNode": "a:8400,b:8400"},
			want: []string{"a:8400", "b:8400"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{Cmd: tt.cmd, Env: tt.env},
			}

			nodes, err := cluster.StorageNodes(req)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				require.Nil(t, nodes)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, nodes)
		})
	}
}

func TestHasStorageNodeFlag(t *testing.T) {
	tests := []struct {
		name string
		cmd  []string
		env  map[string]string
		want bool
	}{
		{name: "none"},
		{name: "flag", cmd: []string{"-storageNode=a:9428"}, want: true},
		{name: "empty-flag", cmd: []string{"-storageNode="}, want: true},
		{name: "flag-without-value", cmd: []string{"-storageNode"}, want: true},
		{name: "empty-env", cmd: []string{"-envflag.enable"}, env: map[string]string{"storageNode": ""}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{Cmd: tt.cmd, Env: tt.env},
			}
			require.Equal(t, tt.want, cluster.HasStorageNodeFlag(req))
		})
	}
}
