package vmalert

import (
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// RuleType is the type of the rule expressions, set with
// [WithDefaultRuleType]: it selects the query language of the expressions
// and the API used to query the datasource.
type RuleType string

// The rule types supported by the "-rule.defaultRuleType" flag.
const (
	// RuleTypePrometheus is for PromQL and MetricsQL expressions, evaluated
	// against a Prometheus-compatible datasource, such as VictoriaMetrics.
	RuleTypePrometheus RuleType = "prometheus"
	// RuleTypeGraphite is for Graphite expressions.
	RuleTypeGraphite RuleType = "graphite"
	// RuleTypeVLogs is for LogsQL expressions evaluated against VictoriaLogs
	// or VictoriaTraces.
	RuleTypeVLogs RuleType = "vlogs"
)

// WithDatasourceURL sets the "-datasource.url" flag to the URL that vmalert
// queries when it evaluates rules. [Run] requires it except in dry-run mode.
//
// Use a URL reachable from the vmalert container, such as
// "http://vmselect:8481/select/0/prometheus" for a VictoriaMetrics cluster
// or "http://vtsingle:10428" for LogsQL rules against VictoriaTraces.
// The URL must be an absolute http or https URL.
func WithDatasourceURL(url string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := validateURL("datasource URL", url); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-" + datasourceURLFlag + "=" + url)(req)
	}
}

// WithRemoteWriteURL sets the "-remoteWrite.url" flag: vmalert writes the
// results of the recording rules and the state of the alerts (the "ALERTS"
// and "ALERTS_FOR_STATE" series) to this URL through Prometheus remote
// write, and appends "/api/v1/write" to it. Like the datasource URL, it is
// resolved inside the container, e.g. "http://vmsingle:8428" for single-node
// VictoriaMetrics or "http://vminsert:8480/insert/0/prometheus" for a
// VictoriaMetrics cluster.
//
// vmalert exits on startup if a rule file has recording rules and no remote
// write URL is set: [Run] then returns an error. The URL must be an absolute
// http or https URL.
func WithRemoteWriteURL(url string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := validateURL("remote write URL", url); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-" + remoteWriteURLFlag + "=" + url)(req)
	}
}

// WithRemoteReadURL sets the "-remoteRead.url" flag: the URL of the
// datasource from which vmalert restores the state of the alerts when it
// starts, by reading the "ALERTS_FOR_STATE" series written through
// [WithRemoteWriteURL]. Like the datasource URL, it is resolved inside the
// container. The URL must be an absolute http or https URL.
func WithRemoteReadURL(url string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := validateURL("remote read URL", url); err != nil {
			return err
		}

		return testcontainers.WithCmdArgs("-remoteRead.url=" + url)(req)
	}
}

// WithNotifierURL adds one "-notifier.url" flag per URL: vmalert sends the
// firing alerts to the Alertmanager at each of these URLs, e.g.
// "http://alertmanager:9093". Like the datasource URL, they are resolved
// inside the container.
//
// At least one URL is required. Each must be an absolute http or https URL.
func WithNotifierURL(urls ...string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if len(urls) == 0 {
			return errors.New("at least one notifier URL is required")
		}

		args := make([]string, 0, len(urls))
		for i, u := range urls {
			if err := validateURL(fmt.Sprintf("notifier URL[%d]", i), u); err != nil {
				return err
			}

			args = append(args, "-"+notifierURLFlag+"="+vmflag.QuoteArrayValue(u))
		}

		return testcontainers.WithCmdArgs(args...)(req)
	}
}

func validateURL(name, value string) error {
	if value == "" {
		return fmt.Errorf("%s must not be empty", name)
	}
	// A later WithEnv option or the container image can supply placeholders.
	// vmalert expands them before it parses its flags.
	if vmflag.HasPlaceholder(value) {
		return nil
	}
	return vmopt.ValidateHTTPURL(name, value)
}

// WithRules copies the rule file read from r into the container and adds a
// "-rule" flag with its path. The file has the format of the Prometheus rule
// files: a "groups" list of alerting and recording rules.
//
// The option can be used several times, also together with [WithRuleFiles]:
// each file gets its own path, "/etc/vmalert/rules/rules-<N>.yml". The
// option returns an error if r is nil.
func WithRules(r io.Reader) testcontainers.CustomizeRequestOption {
	reader := vmopt.ConfigReader("rules", r)
	return func(req *testcontainers.GenericContainerRequest) error {
		rules, err := reader()
		if err != nil {
			return err
		}

		return withRuleFile(req, testcontainers.ContainerFile{Reader: rules}, ".yml")
	}
}

// WithRuleFiles is [WithRules] for the rule files located at paths on the
// host: it copies each file into the container and adds a "-rule" flag with
// its path, "/etc/vmalert/rules/rules-<N>.yml", or ".yaml" if the host file
// has that extension. Host files with the same base name do not collide.
//
// Each path must name a regular file. At least one path is required.
func WithRuleFiles(paths ...string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if len(paths) == 0 {
			return errors.New("at least one rule file path is required")
		}

		for _, p := range paths {
			if err := vmopt.ValidateConfigFile("rule file", p); err != nil {
				return err
			}

			ext := ".yml"
			if strings.EqualFold(filepath.Ext(p), ".yaml") {
				ext = ".yaml"
			}

			if err := withRuleFile(req, testcontainers.ContainerFile{HostFilePath: p}, ext); err != nil {
				return err
			}
		}

		return nil
	}
}

// withRuleFile copies f to the next free rule file path inside the container
// and adds the corresponding "-rule" flag.
func withRuleFile(req *testcontainers.GenericContainerRequest, f testcontainers.ContainerFile, ext string) error {
	occupied := make(map[string]bool, len(req.Files))
	for _, existing := range req.Files {
		dest := path.Clean(existing.ContainerFilePath)
		occupied[strings.TrimSuffix(dest, path.Ext(dest))] = true
	}

	for n := 0; ; n++ {
		base := rulesDir + "rules-" + strconv.Itoa(n)
		if !occupied[base] {
			f.ContainerFilePath = base + ext
			break
		}
	}
	f.FileMode = 0o644

	if err := testcontainers.WithFiles(f)(req); err != nil {
		return err
	}

	return testcontainers.WithCmdArgs("-rule=" + f.ContainerFilePath)(req)
}

// WithEvaluationInterval sets the "-evaluationInterval" flag: how often
// vmalert evaluates the rule groups that do not set their own "interval".
// The default is 1m.
//
// vmalert delays the first evaluation of a group by up to its interval, so a
// short interval, e.g. 1s, makes the rules evaluate soon after the start.
// The option returns an error if d is not positive.
func WithEvaluationInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if d <= 0 {
			return fmt.Errorf("evaluation interval must be positive, got %s", d)
		}

		return testcontainers.WithCmdArgs("-evaluationInterval=" + d.String())(req)
	}
}

// WithExternalLabels adds one "-external.label=name=value" flag per label,
// sorted by name: vmalert adds these labels to the series written by the
// recording rules, to the series of the alerts state and to the alerts sent
// to the notifiers. A value may contain commas and quotes: the option quotes
// it for vmalert.
//
// The option returns an error if a label name is empty or contains "=".
func WithExternalLabels(labels map[string]string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		names := make([]string, 0, len(labels))
		for name := range labels {
			if name == "" {
				return errors.New("external label name must not be empty")
			}

			if strings.Contains(name, "=") {
				return fmt.Errorf("invalid external label name %q: must not contain \"=\"", name)
			}

			names = append(names, name)
		}

		sort.Strings(names)

		args := make([]string, 0, len(names))
		for _, name := range names {
			args = append(args, "-"+externalLabelFlag+"="+vmflag.QuoteArrayValue(name+"="+labels[name]))
		}

		return testcontainers.WithCmdArgs(args...)(req)
	}
}

// WithDryRun sets the "-dryRun" flag: vmalert checks the rule files of
// [WithRules] and [WithRuleFiles], including the expressions and the
// templates of the rules, and exits without evaluating them. The expressions
// are parsed according to their type, see [WithDefaultRuleType]. A dry run
// needs no datasource URL, but at least one rule file: without it [Run]
// returns an error before creating the container.
//
// The default wait checks the exit code and includes the last log line in
// the error if the check fails. [testcontainers.WithWaitStrategy] replaces
// that wait.
func WithDryRun() testcontainers.CustomizeRequestOption {
	return vmopt.WithDryRun()
}

// WithReplay runs vmalert in replay mode, with the "-replay.timeFrom" and
// "-replay.timeTo" flags: instead of evaluating the rules periodically,
// vmalert evaluates them once over the time range between from and to,
// writes the results of the recording rules and the state of the alerts
// through remote write, and exits. The range ends at the current time if to
// is the zero time, including when a previous option set an end time.
// Both timestamps preserve fractional seconds. See
// https://docs.victoriametrics.com/victoriametrics/vmalert/#rules-backfilling.
//
// Replay mode needs a datasource URL and a remote write URL
// ([WithRemoteWriteURL]): without them [Run] returns an error before
// creating the container.
//
// By default [Run] waits for vmalert to exit and returns the last log line
// on failure. The default replay wait has no deadline of its own. Pass a
// context with a deadline to [Run] to limit it. Adding a strategy with
// [testcontainers.WithAdditionalWaitStrategy] puts a 60-second deadline on
// the combined wait. Use [testcontainers.WithAdditionalWaitStrategyAndDeadline]
// to choose a different deadline.
//
// After a successful replay, the samples that vmalert wrote become
// searchable after a ForceFlush on the storage.
//
// Clearing "-replay.timeFrom" with a later command option restores the
// default health check. Use [testcontainers.WithWaitStrategy] to replace
// the default wait in either mode.
//
// The option returns an error if from is the zero time, or if to is neither
// the zero time nor after from.
func WithReplay(from, to time.Time) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if from.IsZero() {
			return errors.New("replay: start time must not be zero")
		}

		start := from.UTC().Format(time.RFC3339Nano)
		end := ""
		if !to.IsZero() {
			end = to.UTC().Format(time.RFC3339Nano)
			if !to.After(from) {
				return fmt.Errorf("replay: end time %s must be after start time %s", end, start)
			}
		}

		return testcontainers.WithCmdArgs("-"+replayTimeFromFlag+"="+start, "-replay.timeTo="+end)(req)
	}
}

// WithDefaultRuleType sets the "-rule.defaultRuleType" flag: the type of the
// expressions of the rule groups that have no "type" field. The default is
// [RuleTypePrometheus]. Use [RuleTypeVLogs] to query VictoriaLogs or
// VictoriaTraces with LogsQL.
//
// vmalert rejects the rule files if the type is not one of the [RuleType]
// constants, and [Run] then returns an error. The option returns an error if
// the type is empty.
func WithDefaultRuleType(ruleType RuleType) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if ruleType == "" {
			return errors.New("default rule type must not be empty")
		}

		return testcontainers.WithCmdArgs("-rule.defaultRuleType=" + string(ruleType))(req)
	}
}
