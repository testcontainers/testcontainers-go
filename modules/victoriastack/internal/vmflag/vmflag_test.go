package vmflag_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
)

func TestQuoteArrayValue(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "plain-url", in: "http://vmsingle:8428/api/v1/write", want: "http://vmsingle:8428/api/v1/write"},
		{name: "label", in: "env=test", want: "env=test"},
		{name: "spaces", in: "a b", want: "a b"},
		{name: "comma", in: "a,b", want: `"a,b"`},
		{name: "double-quote", in: `a"b`, want: `"a\"b"`},
		{name: "single-quote", in: "a'b", want: `"a'b"`},
		{name: "square-brackets", in: "[a]", want: `"[a]"`},
		{name: "curly-brackets", in: "{a}", want: `"{a}"`},
		{name: "backslash-with-comma", in: `a\b,c`, want: `"a\\b,c"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, vmflag.QuoteArrayValue(tt.in))
		})
	}
}

func TestLast(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantValue string
		wantOK    bool
	}{
		{name: "nil-args"},
		{name: "absent", args: []string{"-other=1", "-flag.namex=1", "flag.name=v"}},
		{name: "equals", args: []string{"-flag.name=-a"}, wantValue: "-a", wantOK: true},
		{name: "double-dash-equals", args: []string{"--flag.name=a"}, wantValue: "a", wantOK: true},
		{name: "separate", args: []string{"-flag.name", "a"}, wantValue: "a", wantOK: true},
		{name: "double-dash-separate", args: []string{"--flag.name", "a"}, wantValue: "a", wantOK: true},
		{name: "empty-value", args: []string{"-flag.name="}, wantValue: "", wantOK: true},
		{name: "value-with-equals", args: []string{"-flag.name=k=v"}, wantValue: "k=v", wantOK: true},
		{name: "after-other-flag", args: []string{"-other", "-flag.name=a"}, wantValue: "a", wantOK: true},
		{name: "trailing-without-value", args: []string{"-flag.name"}},
		{name: "trailing-without-value-after-value", args: []string{"-flag.name=a", "-flag.name"}, wantValue: "a", wantOK: true},
		{name: "last-wins", args: []string{"-flag.name=a", "-other", "x", "--flag.name", "b"}, wantValue: "b", wantOK: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, ok := vmflag.Last(tt.args, "flag.name")
			require.Equal(t, tt.wantOK, ok)
			require.Equal(t, tt.wantValue, v)
		})
	}
}

func TestBoolEnabled(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "nil-args"},
		{name: "absent", args: []string{"-other", "-flag.namex"}},
		{name: "single-dash", args: []string{"-flag.name"}, want: true},
		{name: "double-dash", args: []string{"--flag.name"}, want: true},
		{name: "true", args: []string{"-flag.name=true"}, want: true},
		{name: "one", args: []string{"--flag.name=1"}, want: true},
		{name: "upper-true", args: []string{"-flag.name=TRUE"}, want: true},
		{name: "false", args: []string{"-flag.name=false"}},
		{name: "zero", args: []string{"-flag.name=0"}},
		{name: "empty", args: []string{"-flag.name="}},
		{name: "invalid", args: []string{"-flag.name=yes"}},
		{name: "not-a-flag", args: []string{"flag.name"}},
		{name: "separate-value-is-ignored", args: []string{"-flag.name", "false"}, want: true},
		{name: "last-wins-disabled", args: []string{"-flag.name", "-flag.name=false"}},
		{name: "last-wins-enabled", args: []string{"-flag.name=false", "--flag.name"}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, vmflag.BoolEnabled(tt.args, "flag.name"))
		})
	}
}

func TestRequestExpandsEnvironment(t *testing.T) {
	req := &testcontainers.GenericContainerRequest{ContainerRequest: testcontainers.ContainerRequest{
		Cmd: []string{"%{CHECK_FLAG}", "-replay.timeFrom=%{TIME}", "-loggerLevel=%{MISSING}", "%{EMPTY}", "-storageNode=%{NODES}"},
		Env: map[string]string{
			"CHECK_FLAG": "-dryRun=true", "TIME": "",
			"EMPTY": "", "NODES": "node-a,node-b", "MODE": "true", "PREFIX": "VM_",
			"VM_datasource_url": "http://%{HOST}", "HOST": "vmsingle",
		},
	}}
	require.True(t, vmflag.RequestBoolEnabled(req, "dryRun"))
	require.Empty(t, vmflag.ScalarValue(req, "replay.timeFrom"))
	require.False(t, vmflag.HasValue(req, "replay.timeFrom"))
	require.True(t, vmflag.IsSet(req, "replay.timeFrom"))
	require.Equal(t, "%{MISSING}", vmflag.ScalarValue(req, "loggerLevel"))
	require.Equal(t, []string{"node-a", "node-b"}, vmflag.RequestArrayValues(req, "storageNode"))
	require.Equal(t, "%{CHECK_FLAG}", req.Cmd[0])

	req.Cmd = append(req.Cmd, "-envflag.enable=%{MODE}", "-envflag.prefix=%{PREFIX}")
	require.Equal(t, "http://vmsingle", vmflag.ScalarValue(req, "datasource.url"))

	req.Env["CHECK_FLAG"] = "-dryRun=%{MODE}"
	require.True(t, vmflag.RequestBoolEnabled(req, "dryRun"))
	req.Env["MODE"] = "%{CHECK_FLAG}"
	require.False(t, vmflag.RequestBoolEnabled(req, "dryRun"))
	require.Contains(t, vmflag.ScalarValue(req, "dryRun"), "%{CHECK_FLAG}")
}

func TestEnvValue(t *testing.T) {
	tests := []struct {
		name string
		cmd  []string
		env  map[string]string
		want string
	}{
		{name: "no-envflag", env: map[string]string{"flag_name": "v"}},
		{
			name: "envflag-disabled",
			cmd:  []string{"-envflag.enable", "-envflag.enable=false"},
			env:  map[string]string{"flag_name": "v"},
		},
		{
			name: "envflag-enabled",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag_name": "v"},
			want: "v",
		},
		{
			name: "envflag-enabled-explicitly",
			cmd:  []string{"--envflag.enable=true"},
			env:  map[string]string{"flag_name": "v"},
			want: "v",
		},
		{name: "env-unset", cmd: []string{"-envflag.enable"}},
		{
			name: "dotted-name-not-matched",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag.name": "v"},
		},
		{
			name: "prefix",
			cmd:  []string{"-envflag.enable", "-envflag.prefix=VM_"},
			env:  map[string]string{"VM_flag_name": "v", "flag_name": "other"},
			want: "v",
		},
		{
			name: "prefix-separate-value",
			cmd:  []string{"-envflag.enable", "--envflag.prefix", "VM_"},
			env:  map[string]string{"VM_flag_name": "v"},
			want: "v",
		},
		{
			name: "prefix-required",
			cmd:  []string{"-envflag.enable", "-envflag.prefix=VM_"},
			env:  map[string]string{"flag_name": "v"},
		},
		{
			name: "other-prefix-not-matched",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"VM_flag_name": "v"},
		},
		{
			name: "last-prefix-wins",
			cmd:  []string{"-envflag.enable", "-envflag.prefix=A_", "-envflag.prefix=B_"},
			env:  map[string]string{"A_flag_name": "a", "B_flag_name": "b"},
			want: "b",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{Cmd: tt.cmd, Env: tt.env},
			}
			require.Equal(t, tt.want, vmflag.EnvValue(req, "flag.name"))
		})
	}
}

func TestIsSet(t *testing.T) {
	tests := []struct {
		name string
		cmd  []string
		env  map[string]string
		want bool
	}{
		{name: "empty-request"},
		{name: "cmd-other-flags", cmd: []string{"-other=1", "-flag.namex=1", "-flag", "-flag.name.sub=v"}},
		{name: "cmd", cmd: []string{"-flag.name=v"}, want: true},
		{name: "cmd-double-dash", cmd: []string{"--flag.name=v"}, want: true},
		{name: "cmd-without-value", cmd: []string{"-flag.name"}, want: true},
		{name: "cmd-separate-value", cmd: []string{"--flag.name", "v"}, want: true},
		{name: "cmd-empty-value", cmd: []string{"-flag.name="}, want: true},
		{name: "cmd-bool-false", cmd: []string{"-flag.name=false"}, want: true},
		{name: "cmd-triple-dash", cmd: []string{"---flag.name"}},
		{name: "cmd-not-a-flag", cmd: []string{"flag.name"}},
		{name: "cmd-value-of-other-flag", cmd: []string{"-other=-flag.name"}},
		{name: "env-without-envflag", env: map[string]string{"flag_name": "v"}},
		{
			name: "env-with-envflag",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag_name": "v"},
			want: true,
		},
		{
			name: "empty-env-with-envflag",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag_name": ""},
		},
		{
			name: "env-with-prefix",
			cmd:  []string{"-envflag.enable=1", "-envflag.prefix", "VM_"},
			env:  map[string]string{"VM_flag_name": "v"},
			want: true,
		},
		{
			name: "env-without-prefix",
			cmd:  []string{"-envflag.enable", "-envflag.prefix=VM_"},
			env:  map[string]string{"flag_name": "v"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{Cmd: tt.cmd, Env: tt.env},
			}
			require.Equal(t, tt.want, vmflag.IsSet(req, "flag.name"))
		})
	}
}

func TestRequestArrayValues(t *testing.T) {
	tests := []struct {
		name string
		cmd  []string
		env  map[string]string
		want []string
	}{
		{name: "empty-request"},
		{
			name: "cmd",
			cmd:  []string{"-flag.name=a,b", "-other=x,y", "--flag.name", "c", "-flag.name", "d", "--flag.name=e"},
			want: []string{"a", "b", "c", "d", "e"},
		},
		{name: "cmd-empty", cmd: []string{"-flag.name="}, want: []string{""}},
		{name: "cmd-several-empty", cmd: []string{"-flag.name=a", "-flag.name="}, want: []string{"a", ""}},
		{name: "cmd-empty-items", cmd: []string{"-flag.name=,a,,b,"}, want: []string{"", "a", "", "b", ""}},
		{name: "cmd-trailing-without-value", cmd: []string{"-flag.name"}, want: []string{""}},
		{name: "cmd-trailing-without-value-after-value", cmd: []string{"-flag.name=a", "-flag.name"}, want: []string{"a"}},
		{
			// Quotes and brackets are not interpreted.
			name: "cmd-quotes-and-brackets",
			cmd:  []string{`-flag.name="a,b",[c,d]`},
			want: []string{`"a`, `b"`, "[c", "d]"},
		},
		{
			name: "cmd-wins-over-env",
			cmd:  []string{"-envflag.enable", "-flag.name="},
			env:  map[string]string{"flag_name": "a"},
			want: []string{""},
		},
		{name: "env-without-envflag", env: map[string]string{"flag_name": "a"}},
		{
			name: "env",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag_name": "a,b"},
			want: []string{"a", "b"},
		},
		{
			name: "empty-env",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag_name": ""},
			want: []string{""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{Cmd: tt.cmd, Env: tt.env},
			}
			require.Equal(t, tt.want, vmflag.RequestArrayValues(req, "flag.name"))
		})
	}
}

func TestHasValue(t *testing.T) {
	tests := []struct {
		name string
		cmd  []string
		env  map[string]string
		want bool
	}{
		{name: "empty-request"},
		{name: "cmd", cmd: []string{"-flag.name=v"}, want: true},
		{name: "cmd-separate-value", cmd: []string{"--flag.name", "v"}, want: true},
		{name: "cmd-empty-value", cmd: []string{"-flag.name="}},
		{name: "cmd-without-value", cmd: []string{"-flag.name"}},
		{name: "explicit-empty-overrides-environment", cmd: []string{"-envflag.enable", "-flag.name="}, env: map[string]string{"flag_name": "value"}},
		{name: "cmd-one-value-of-several", cmd: []string{"-flag.name=", "-flag.name=v", "-flag.name="}, want: true},
		{name: "env-without-envflag", env: map[string]string{"flag_name": "v"}},
		{
			name: "env-with-envflag",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag_name": "v"},
			want: true,
		},
		{
			name: "empty-env-with-envflag",
			cmd:  []string{"-envflag.enable"},
			env:  map[string]string{"flag_name": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{Cmd: tt.cmd, Env: tt.env},
			}
			require.Equal(t, tt.want, vmflag.HasValue(req, "flag.name"))
		})
	}
}
