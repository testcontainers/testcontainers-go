// Package vmopt holds the options of the command-line flags that several
// components accept, such as the retention, deduplication, relabeling,
// vmalert proxy and dry run flags: the public packages of these components
// wrap them, with their own documentation. It also holds the validation of
// the http and https URLs that the options of the module take, and the wait
// strategies that add the last log line of an exited container to their
// errors.
package vmopt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"
	"unicode"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/wait"
)

// DryRunFlag is the boolean flag that makes a component check its
// configuration files and exit.
const DryRunFlag = "dryRun"

// maxLogLineSize limits how much of the last log line is included in the
// returned errors.
const maxLogLineSize = 4 << 10

// relabelConfigPath is the path inside the container of the relabeling
// rules file copied by [WithRelabelConfig] and [WithRelabelConfigFile].
const relabelConfigPath = "/etc/victoriametrics/relabel.yml"

// WithRetentionPeriod sets the "-retentionPeriod" flag. The option returns an
// error if period is empty.
func WithRetentionPeriod(period string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := ValidateRetentionPeriod(period); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-retentionPeriod=" + period)(req)
	}
}

// ValidateRetentionPeriod returns an error if period is empty.
func ValidateRetentionPeriod(period string) error {
	if period == "" {
		return errors.New("retention period must not be empty")
	}
	return nil
}

// WithDedupMinScrapeInterval sets the "-dedup.minScrapeInterval" flag. The
// option returns an error if d is negative.
func WithDedupMinScrapeInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := ValidateDedupMinScrapeInterval(d); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-dedup.minScrapeInterval=" + d.String())(req)
	}
}

// ValidateDedupMinScrapeInterval returns an error if d is negative.
func ValidateDedupMinScrapeInterval(d time.Duration) error {
	if d < 0 {
		return fmt.Errorf("dedup min scrape interval must not be negative, got %s", d)
	}

	return nil
}

// WithLatencyOffset sets the "-search.latencyOffset" flag of VictoriaMetrics
// and VictoriaTraces. The option returns an error if d is negative.
func WithLatencyOffset(d time.Duration) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := ValidateLatencyOffset(d); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-search.latencyOffset=" + d.String())(req)
	}
}

// ValidateLatencyOffset returns an error if d is negative.
func ValidateLatencyOffset(d time.Duration) error {
	if d < 0 {
		return fmt.Errorf("latency offset must not be negative, got %s", d)
	}
	return nil
}

// WithIndexFlushInterval sets the "-insert.indexFlushInterval" flag of
// VictoriaTraces. The option returns an error if d is not positive.
func WithIndexFlushInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := ValidateIndexFlushInterval(d); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-insert.indexFlushInterval=" + d.String())(req)
	}
}

// ValidateIndexFlushInterval returns an error if d is not positive.
func ValidateIndexFlushInterval(d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("index flush interval must be positive, got %s", d)
	}
	return nil
}

// WithClusterNativeListenAddr sets the "-clusternativeListenAddr" flag of
// vminsert and vmselect. The option returns an error if addr is empty.
func WithClusterNativeListenAddr(addr string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if addr == "" {
			return errors.New("cluster native listen address must not be empty")
		}

		return testcontainers.WithCmdArgs("-clusternativeListenAddr=" + addr)(req)
	}
}

// WithDisableCache sets the "-search.disableCache" flag.
func WithDisableCache() testcontainers.CustomizeRequestOption {
	return testcontainers.WithCmdArgs("-search.disableCache")
}

// WithScrapeConfig copies the scrape configuration from r to containerPath
// and points -promscrape.config at the copied file.
func WithScrapeConfig(containerPath string, r io.Reader) testcontainers.CustomizeRequestOption {
	read := ConfigReader("scrape config", r)
	return func(req *testcontainers.GenericContainerRequest) error {
		reader, err := read()
		if err != nil {
			return err
		}

		return withConfigFile(req, "-promscrape.config", containerPath, testcontainers.ContainerFile{Reader: reader})
	}
}

// WithScrapeConfigFile loads the scrape configuration from hostPath.
func WithScrapeConfigFile(containerPath, hostPath string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := ValidateConfigFile("scrape config file", hostPath); err != nil {
			return err
		}

		return withConfigFile(req, "-promscrape.config", containerPath, testcontainers.ContainerFile{HostFilePath: hostPath})
	}
}

// WithRelabelConfig copies the relabeling rules read from r to
// "/etc/victoriametrics/relabel.yml" inside the container and sets the
// "-relabelConfig" flag. The option returns an error if r is nil.
func WithRelabelConfig(r io.Reader) testcontainers.CustomizeRequestOption {
	read := ConfigReader("relabel config", r)
	return func(req *testcontainers.GenericContainerRequest) error {
		reader, err := read()
		if err != nil {
			return err
		}

		return withConfigFile(req, "-relabelConfig", relabelConfigPath, testcontainers.ContainerFile{Reader: reader})
	}
}

// WithRelabelConfigFile copies the relabeling rules file located at path on
// the host to "/etc/victoriametrics/relabel.yml" inside the container and
// sets the "-relabelConfig" flag. The option returns an error if path is
// empty.
func WithRelabelConfigFile(path string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := ValidateConfigFile("relabel config file", path); err != nil {
			return err
		}

		return withConfigFile(req, "-relabelConfig", relabelConfigPath, testcontainers.ContainerFile{HostFilePath: path})
	}
}

func withConfigFile(req *testcontainers.GenericContainerRequest, flag, containerPath string, f testcontainers.ContainerFile) error {
	f.ContainerFilePath = containerPath
	f.FileMode = 0o644
	if err := testcontainers.WithFiles(f)(req); err != nil {
		return err
	}

	return testcontainers.WithCmdArgs(flag + "=" + containerPath)(req)
}

// WithVMAlertProxyURL sets the "-vmalert.proxyURL" flag. The option returns
// an error if the URL is not valid, see [ValidateVMAlertProxyURL].
func WithVMAlertProxyURL(rawURL string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := ValidateVMAlertProxyURL(rawURL); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-vmalert.proxyURL=" + rawURL)(req)
	}
}

// ValidateVMAlertProxyURL returns an error if rawURL is not an absolute http
// or https URL, see [ValidateHTTPURL].
func ValidateVMAlertProxyURL(rawURL string) error {
	return ValidateHTTPURL("vmalert proxy URL", rawURL)
}

// ValidateHTTPURL returns an error if rawURL is not an absolute http or https
// URL. what names the URL in the error, e.g. "webhook URL".
func ValidateHTTPURL(what, rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("invalid %s: must be an absolute http or https URL", what)
	}
	return nil
}

// WithRemoteWriteURL appends one remote-write flag for each agent destination.
func WithRemoteWriteURL(urls ...string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if len(urls) == 0 {
			return errors.New("at least one remote write URL is required")
		}
		args := make([]string, 0, len(urls))
		for _, u := range urls {
			if u == "" {
				return errors.New("remote write URL must not be empty")
			}
			args = append(args, "-remoteWrite.url="+vmflag.QuoteArrayValue(u))
		}
		return testcontainers.WithCmdArgs(args...)(req)
	}
}

// RequireRemoteWriteURL checks that an agent has a forwarding destination.
func RequireRemoteWriteURL(req *testcontainers.GenericContainerRequest) error {
	if !vmflag.HasValue(req, "remoteWrite.url") {
		return errors.New("remote write URL is required: use WithRemoteWriteURL")
	}
	return nil
}

// WithDryRun appends the "-dryRun" flag to the command.
func WithDryRun() testcontainers.CustomizeRequestOption {
	return testcontainers.WithCmdArgs("-" + DryRunFlag)
}

// DryRunEnabled reports whether the final request enables -dryRun.
func DryRunEnabled(req *testcontainers.GenericContainerRequest) bool {
	return vmflag.RequestBoolEnabled(req, DryRunFlag)
}

// ScrapeDryRunEnabled also recognizes the scrape config check supported
// by VictoriaMetrics single-node and vmagent.
func ScrapeDryRunEnabled(req *testcontainers.GenericContainerRequest) bool {
	return DryRunEnabled(req) || vmflag.RequestBoolEnabled(req, "promscrape.config.dryRun")
}

// WithDryRunWait chooses the readiness check from the container's own command
// and environment. Docker retains both when it reuses a named container.
func WithDryRunWait(serverWait wait.Strategy, isDryRun func(*testcontainers.GenericContainerRequest) bool) testcontainers.CustomizeRequestOption {
	return testcontainers.WithWaitStrategy(wait.ForNop(func(ctx context.Context, target wait.StrategyTarget) error {
		inspect, err := target.Inspect(ctx)
		if err != nil {
			return fmt.Errorf("inspect container configuration: %w", err)
		}
		var req testcontainers.GenericContainerRequest
		req.Cmd = inspect.Args
		req.Env = vmflag.EnvMap(inspect.Config.Env)
		if isDryRun(&req) {
			return DryRunWait.WaitUntilReady(ctx, target)
		}
		return serverWait.WaitUntilReady(ctx, target)
	}))
}

// DryRunWait is the wait strategy of a dry run.
var DryRunWait = ExitWait{Task: "dry run", Failure: "configuration check failed"}

// ExitWait is the wait strategy of the containers that run a task and exit,
// such as a dry run: it waits until the container exits, and returns an
// error with the last log line, which describes the problem, if the exit
// code is not 0.
type ExitWait struct {
	// Task names the task in the description of the strategy and in the
	// errors, e.g. "dry run".
	Task string

	// Failure describes a non-zero exit code in the errors, e.g.
	// "configuration check failed".
	Failure string
}

// String returns a human-readable description of the wait strategy.
func (w ExitWait) String() string {
	return w.Task + " to complete"
}

// WaitUntilReady implements [wait.Strategy].
func (w ExitWait) WaitUntilReady(ctx context.Context, target wait.StrategyTarget) error {
	if err := wait.ForExit().WaitUntilReady(ctx, target); err != nil {
		return fmt.Errorf("%s: %w", w.Task, err)
	}

	state, err := target.State(ctx)
	if err != nil {
		return fmt.Errorf("%s: container state: %w", w.Task, err)
	}

	if state.ExitCode == 0 {
		return nil
	}

	return fmt.Errorf("%s: %s with exit code %d: %s", w.Task, w.Failure, state.ExitCode, lastLogLine(ctx, target))
}

// StateContainer reports the current process state even after a one-shot task exits.
type StateContainer struct {
	testcontainers.Container
}

// IsRunning checks Docker because the core container caches successful starts.
func (c StateContainer) IsRunning() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, err := c.State(ctx)
	return err == nil && state.Running
}

// LastLogLineWait wraps the wait strategy of a long-running container: if the
// wrapped strategy fails and the container is no longer running (e.g. it
// exited on startup because of an invalid configuration), the error also
// includes the last log line, which usually describes the problem.
type LastLogLineWait struct {
	// Strategy is the wrapped wait strategy.
	Strategy wait.Strategy
}

// String returns a human-readable description of the wait strategy.
func (w LastLogLineWait) String() string {
	if s, ok := w.Strategy.(fmt.Stringer); ok {
		return s.String()
	}

	return fmt.Sprintf("%T", w.Strategy)
}

// WaitUntilReady implements [wait.Strategy].
func (w LastLogLineWait) WaitUntilReady(ctx context.Context, target wait.StrategyTarget) error {
	err := w.Strategy.WaitUntilReady(ctx, target)
	if err == nil {
		return nil
	}

	// The wait context may have expired: inspect the container with a fresh
	// one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	state, stateErr := target.State(ctx)
	if stateErr != nil || state.Running {
		return err
	}

	return fmt.Errorf("%w: %s", err, lastLogLine(ctx, target))
}

// lastLogLine returns the last non-empty line of the container logs, at most
// maxLogLineSize bytes long, or a placeholder if the logs cannot be read.
func lastLogLine(ctx context.Context, target wait.StrategyTarget) string {
	logs, err := target.Logs(ctx)
	if err != nil {
		return "(cannot read logs: " + err.Error() + ")"
	}
	defer logs.Close()

	reader := bufio.NewReader(logs)
	var line, last []byte
	for {
		part, more, err := reader.ReadLine()
		if err == io.EOF {
			if len(line) > 0 {
				last = line
			}
			return string(bytes.TrimSpace(last))
		}
		if err != nil {
			return "(cannot read logs: " + err.Error() + ")"
		}
		if len(line) == 0 {
			part = bytes.TrimLeftFunc(part, unicode.IsSpace)
		}
		remaining := maxLogLineSize - len(line)
		line = append(line, part[:min(remaining, len(part))]...)
		if !more && len(line) > 0 {
			last, line = line, last[:0]
		}
	}
}
