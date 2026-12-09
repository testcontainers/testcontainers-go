package vmopt_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
	"github.com/testcontainers/testcontainers-go/wait"
)

// fakeTarget implements the container operations used by the wait strategies.
type fakeTarget struct {
	wait.StrategyTarget

	inspect    *container.InspectResponse
	state      *container.State
	stateErr   error
	logs       string
	logsErr    error
	logsCalled bool
}

func (t *fakeTarget) Inspect(context.Context) (*container.InspectResponse, error) {
	return t.inspect, nil
}

func (t *fakeTarget) State(context.Context) (*container.State, error) {
	return t.state, t.stateErr
}

func (t *fakeTarget) Logs(context.Context) (io.ReadCloser, error) {
	t.logsCalled = true
	if t.logsErr != nil {
		return nil, t.logsErr
	}

	return io.NopCloser(strings.NewReader(t.logs)), nil
}

// fakeStrategy is a wait.Strategy that returns err.
type fakeStrategy struct{ err error }

func (s fakeStrategy) WaitUntilReady(context.Context, wait.StrategyTarget) error {
	return s.err
}

func TestOptions(t *testing.T) {
	tests := []struct {
		name    string
		opt     testcontainers.CustomizeRequestOption
		wantCmd []string
	}{
		{name: "retention-period", opt: vmopt.WithRetentionPeriod("2w"), wantCmd: []string{"-retentionPeriod=2w"}},
		{
			name:    "dedup-min-scrape-interval",
			opt:     vmopt.WithDedupMinScrapeInterval(30 * time.Second),
			wantCmd: []string{"-dedup.minScrapeInterval=30s"},
		},
		{
			name:    "zero-dedup-min-scrape-interval",
			opt:     vmopt.WithDedupMinScrapeInterval(0),
			wantCmd: []string{"-dedup.minScrapeInterval=0s"},
		},
		{name: "latency-offset", opt: vmopt.WithLatencyOffset(0), wantCmd: []string{"-search.latencyOffset=0s"}},
		{
			name:    "index-flush-interval",
			opt:     vmopt.WithIndexFlushInterval(time.Second),
			wantCmd: []string{"-insert.indexFlushInterval=1s"},
		},
		{
			name:    "cluster-native-listen-addr",
			opt:     vmopt.WithClusterNativeListenAddr(":8400"),
			wantCmd: []string{"-clusternativeListenAddr=:8400"},
		},
		{name: "disable-cache", opt: vmopt.WithDisableCache(), wantCmd: []string{"-search.disableCache"}},
		{
			name:    "vmalert-proxy-url",
			opt:     vmopt.WithVMAlertProxyURL("http://vmalert:8880"),
			wantCmd: []string{"-vmalert.proxyURL=http://vmalert:8880"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req testcontainers.GenericContainerRequest
			require.NoError(t, tt.opt(&req))
			require.Equal(t, tt.wantCmd, req.Cmd)
		})
	}
}

func TestOptions_invalid(t *testing.T) {
	tests := []struct {
		name    string
		opt     testcontainers.CustomizeRequestOption
		wantErr string
	}{
		{name: "empty-retention-period", opt: vmopt.WithRetentionPeriod(""), wantErr: "retention period must not be empty"},
		{
			name:    "negative-dedup-min-scrape-interval",
			opt:     vmopt.WithDedupMinScrapeInterval(-time.Second),
			wantErr: "dedup min scrape interval must not be negative, got -1s",
		},
		{
			name:    "negative-latency-offset",
			opt:     vmopt.WithLatencyOffset(-time.Second),
			wantErr: "latency offset must not be negative, got -1s",
		},
		{
			name:    "zero-index-flush-interval",
			opt:     vmopt.WithIndexFlushInterval(0),
			wantErr: "index flush interval must be positive, got 0s",
		},
		{
			name:    "empty-cluster-native-listen-addr",
			opt:     vmopt.WithClusterNativeListenAddr(""),
			wantErr: "cluster native listen address must not be empty",
		},
		{name: "nil-relabel-config", opt: vmopt.WithRelabelConfig(nil), wantErr: "relabel config reader must not be nil"},
		{name: "empty-relabel-config-file", opt: vmopt.WithRelabelConfigFile(""), wantErr: "relabel config file path must not be empty"},
		{name: "empty-vmalert-proxy-url", opt: vmopt.WithVMAlertProxyURL(""), wantErr: `invalid vmalert proxy URL: must be an absolute http or https URL`},
		{name: "vmalert-proxy-url-without-scheme", opt: vmopt.WithVMAlertProxyURL("vmalert:8880"), wantErr: `invalid vmalert proxy URL: must be an absolute http or https URL`},
		{
			name:    "vmalert-proxy-url-with-invalid-userinfo",
			opt:     vmopt.WithVMAlertProxyURL("http://user:se%cret@vmalert:8880"),
			wantErr: `invalid vmalert proxy URL: must be an absolute http or https URL`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req testcontainers.GenericContainerRequest
			require.EqualError(t, tt.opt(&req), tt.wantErr)
			require.Empty(t, req.Cmd)
			require.Empty(t, req.Files)
		})
	}
}

func TestConfigReader(t *testing.T) {
	t.Run("concurrent-reuse", func(t *testing.T) {
		const contents = "a: b\n"
		read := vmopt.ConfigReader("config", strings.NewReader(contents))
		for _, name := range []string{"first", "second"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				reader, err := read()
				require.NoError(t, err)
				data, err := io.ReadAll(reader)
				require.NoError(t, err)
				require.Equal(t, contents, string(data))
			})
		}
	})
	t.Run("read-error", func(t *testing.T) {
		cause := errors.New("unavailable")
		read := vmopt.ConfigReader("config", iotest.ErrReader(cause))
		for range 2 {
			reader, err := read()
			require.ErrorIs(t, err, cause)
			require.Nil(t, reader)
		}
	})
}

func TestWithRelabelConfig(t *testing.T) {
	const path = "/etc/victoriametrics/relabel.yml"
	const rules = "- action: drop\n  source_labels: [env]\n  regex: dev\n"

	opt := vmopt.WithRelabelConfig(strings.NewReader(rules))
	for range 2 {
		var req testcontainers.GenericContainerRequest
		require.NoError(t, opt(&req))
		require.Equal(t, []string{"-relabelConfig=" + path}, req.Cmd)
		require.Len(t, req.Files, 1)
		file := req.Files[0]
		require.Equal(t, path, file.ContainerFilePath)
		require.Equal(t, int64(0o644), file.FileMode)
		data, err := io.ReadAll(file.Reader)
		require.NoError(t, err)
		require.Equal(t, rules, string(data))
	}

	hostPath := filepath.Join(t.TempDir(), "relabel.yml")
	require.NoError(t, os.WriteFile(hostPath, []byte(rules), 0o600))
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vmopt.WithRelabelConfigFile(hostPath)(&req))
	require.Equal(t, []testcontainers.ContainerFile{{HostFilePath: hostPath, ContainerFilePath: path, FileMode: 0o644}}, req.Files)
}

func TestWithDryRun(t *testing.T) {
	var req testcontainers.GenericContainerRequest
	require.NoError(t, vmopt.WithDryRun()(&req))
	require.Equal(t, []string{"-dryRun"}, req.Cmd)

	// The wait strategy waits until the container exits, and fails unless
	// the exit code is 0.
	tests := []struct {
		name    string
		target  *fakeTarget
		wantErr string
	}{
		{
			name:   "success",
			target: &fakeTarget{state: &container.State{Status: container.StateExited}},
		},
		{
			name:    "failure",
			target:  &fakeTarget{state: &container.State{Status: container.StateExited, ExitCode: 2}, logs: "line1\nfatal: bad rules\n"},
			wantErr: "dry run: configuration check failed with exit code 2: fatal: bad rules",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := vmopt.DryRunWait.WaitUntilReady(t.Context(), tt.target)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}

			require.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestDryRunWaitOptions(t *testing.T) {
	health := errors.New("health check called")
	custom := errors.New("custom wait called")
	enableEnv := testcontainers.WithCmdArgs("-envflag.enable", "-envflag.prefix=VM_")
	env := testcontainers.WithEnv(map[string]string{"VM_dryRun": "true"})
	raw := testcontainers.WithCmdArgs("--dryRun")
	entrypoint := testcontainers.WithEntrypoint("/app", "-dryRun")
	disable := testcontainers.WithCmdArgs("-dryRun=false")
	replace := testcontainers.WithWaitStrategy(fakeStrategy{err: custom})
	add := testcontainers.WithAdditionalWaitStrategy(fakeStrategy{err: custom})

	for _, tt := range []struct {
		name string
		opts []testcontainers.ContainerCustomizer
		want error
	}{
		{"raw-flag", []testcontainers.ContainerCustomizer{raw}, nil},
		{"entrypoint-flag", []testcontainers.ContainerCustomizer{entrypoint}, nil},
		{"cmd-overrides-entrypoint", []testcontainers.ContainerCustomizer{disable, entrypoint}, health},
		{"environment", []testcontainers.ContainerCustomizer{enableEnv, env}, nil},
		{"disabled-environment", []testcontainers.ContainerCustomizer{env}, health},
		{"cli-overrides-environment", []testcontainers.ContainerCustomizer{env, enableEnv, disable}, health},
		{"later-option-enables", []testcontainers.ContainerCustomizer{disable, vmopt.WithDryRun()}, nil},
		{"later-flag-disables", []testcontainers.ContainerCustomizer{vmopt.WithDryRun(), disable}, health},
		{"replaced-command", []testcontainers.ContainerCustomizer{vmopt.WithDryRun(), testcontainers.WithCmd()}, health},
		{"replace-before", []testcontainers.ContainerCustomizer{replace, vmopt.WithDryRun()}, custom},
		{"replace-after", []testcontainers.ContainerCustomizer{vmopt.WithDryRun(), replace}, custom},
		{"additional-wait", []testcontainers.ContainerCustomizer{add, vmopt.WithDryRun()}, custom},
		{"health-before-additional-wait", []testcontainers.ContainerCustomizer{add}, health},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var req testcontainers.GenericContainerRequest
			req.Entrypoint = []string{"/app"}
			require.NoError(t, vmopt.WithDryRunWait(fakeStrategy{err: health}, vmopt.DryRunEnabled)(&req))
			for _, opt := range tt.opts {
				require.NoError(t, opt.Customize(&req))
			}
			config := &container.Config{Entrypoint: req.Entrypoint, Cmd: req.Cmd}
			for k, v := range req.Env {
				config.Env = append(config.Env, k+"="+v)
			}
			target := &fakeTarget{
				inspect: &container.InspectResponse{
					Path:   req.Entrypoint[0],
					Args:   slices.Concat(req.Entrypoint[1:], req.Cmd),
					Config: config,
				},
				state: &container.State{Status: container.StateExited},
			}
			require.ErrorIs(t, req.WaitingFor.WaitUntilReady(t.Context(), target), tt.want)
		})
	}
}

func TestLastLogLineWait(t *testing.T) {
	const lastLine = "fatal: cannot reach https://demo:pass@backend.example/api?token=test"
	errWait := errors.New("wait failed")

	tests := []struct {
		name         string
		waitErr      error
		target       *fakeTarget
		wantErr      string
		wantLogsRead bool
	}{
		{
			name:    "ready",
			waitErr: nil,
			target:  &fakeTarget{state: &container.State{Running: true}},
		},
		{
			name:    "running",
			waitErr: errWait,
			target:  &fakeTarget{state: &container.State{Running: true}, logs: "line1\n"},
			wantErr: errWait.Error(),
		},
		{
			name:         "exited",
			waitErr:      errWait,
			target:       &fakeTarget{state: &container.State{ExitCode: 1}, logs: "line1\n" + lastLine + "\n\n"},
			wantErr:      errWait.Error() + ": " + lastLine,
			wantLogsRead: true,
		},
		{
			name:         "long-log-line",
			waitErr:      errWait,
			target:       &fakeTarget{state: &container.State{ExitCode: 1}, logs: "older\n" + strings.Repeat("x", 16384) + "\n  \n"},
			wantErr:      errWait.Error() + ": " + strings.Repeat("x", 4096),
			wantLogsRead: true,
		},
		{
			name:         "final-line-fills-buffer-without-newline",
			waitErr:      errWait,
			target:       &fakeTarget{state: &container.State{ExitCode: 1}, logs: strings.Repeat("x", 8192)},
			wantErr:      errWait.Error() + ": " + strings.Repeat("x", 4096),
			wantLogsRead: true,
		},
		{
			name:         "exited-logs-error",
			waitErr:      errWait,
			target:       &fakeTarget{state: &container.State{ExitCode: 1}, logsErr: errors.New("no logs")},
			wantErr:      errWait.Error() + ": (cannot read logs: no logs)",
			wantLogsRead: true,
		},
		{
			name:    "state-error",
			waitErr: errWait,
			target:  &fakeTarget{stateErr: errors.New("no state")},
			wantErr: errWait.Error(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := vmopt.LastLogLineWait{Strategy: fakeStrategy{err: tt.waitErr}}

			err := w.WaitUntilReady(context.Background(), tt.target)
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errWait)
				require.EqualError(t, err, tt.wantErr)
			}

			require.Equal(t, tt.wantLogsRead, tt.target.logsCalled)
		})
	}
}

func TestLastLogLineWait_String(t *testing.T) {
	require.Equal(t, "vmopt_test.fakeStrategy", vmopt.LastLogLineWait{Strategy: fakeStrategy{}}.String())
	require.Contains(t, vmopt.LastLogLineWait{Strategy: wait.ForHTTP("/-/ready")}.String(), "/-/ready")
}

func TestValidateHTTPURL(t *testing.T) {
	tests := []struct {
		rawURL  string
		wantErr string
	}{
		{rawURL: "http://vmalert:8880"},
		{rawURL: "https://user:pass@backend/api?query=test#fragment"},
		{rawURL: "http://:80/api", wantErr: `invalid url prefix: must be an absolute http or https URL`},
		{rawURL: "ftp://user:pass@backend/api?key=test#fragment", wantErr: `invalid url prefix: must be an absolute http or https URL`},
		{rawURL: "https://user:pass@backend:bad/api?key=test", wantErr: `invalid url prefix: must be an absolute http or https URL`},
	}

	for _, tt := range tests {
		t.Run(tt.rawURL, func(t *testing.T) {
			err := vmopt.ValidateHTTPURL("url prefix", tt.rawURL)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.wantErr)
		})
	}
}
