// Package vmalert provides a Testcontainers module for vmalert. It evaluates
// alerting and recording rules against VictoriaMetrics, VictoriaLogs, or
// VictoriaTraces. It sends firing alerts to Alertmanager-compatible notifiers
// and can store recording rule results and alert state via Prometheus remote
// write.
package vmalert

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// httpPort is the port of the vmalert HTTP server, serving the API, the
	// web UI and the metrics.
	httpPort = "8880/tcp"

	// rulesDir is the directory inside the container where the rule files
	// are copied to.
	rulesDir = "/etc/vmalert/rules/"

	datasourceURLFlag     = "datasource.url"
	notifierURLFlag       = "notifier.url"
	notifierConfigFlag    = "notifier.config"
	notifierBlackholeFlag = "notifier.blackhole"
	externalLabelFlag     = "external.label"
	ruleFlag              = "rule"
	remoteWriteURLFlag    = "remoteWrite.url"
	replayTimeFromFlag    = "replay.timeFrom"
)

// replayWait is the wait strategy of [WithReplay].
var replayWait = vmopt.ExitWait{Task: "replay", Failure: "rules replay failed"}

// Container represents the vmalert container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run creates an instance of the vmalert container type.
//
// vmalert does not start without a datasource URL: Run returns an error,
// before creating the container, if the final command does not set a
// non-empty "-datasource.url" flag. Set it with [WithDatasourceURL]. A dry
// run ([WithDryRun]) needs a rule file instead.
//
// Alerting rules require a notifier. Use [WithNotifierURL] to send alerts to
// Alertmanager, or pass "-notifier.blackhole" to discard them explicitly.
// In server mode, Run rejects combining a blackhole with a notifier URL or
// config. Dry runs and replays skip notifier initialization.
//
// Run also finds the datasource URL and the notifier flags in the
// environment variables that vmalert reads when "-envflag.enable" is set.
//
// The container exposes the HTTP port 8880. Run waits until "/health"
// returns 200, which happens after vmalert has loaded the rule files: a rule
// file that it rejects makes it exit, and Run returns an error. With
// a dry run or a replay, Run waits for the container to exit instead. The
// final "-dryRun" and "-replay.timeFrom" values determine the default wait,
// including values supplied through environment variables. When reusing a
// container, Run reads these values from its existing Docker configuration.
// A custom wait strategy replaces the default in all modes.
//
// The module options and [testcontainers.WithCmdArgs] append their flags to
// the container command in the order they are passed to Run: the last value
// of a flag wins, except for the array flags, such as "-rule",
// "-notifier.url" and "-external.label", which keep every value.
// [testcontainers.WithCmd] replaces the flags set by the options passed
// before it.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	ctr, err := testcontainers.Run(ctx, img, moduleOptions(opts...)...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: vmopt.StateContainer{Container: ctr}}
	}

	if err != nil {
		return c, fmt.Errorf("run vmalert: %w", err)
	}

	return c, nil
}

// HTTPEndpoint returns the base URL of the vmalert HTTP server, in the form
// "http://host:port". It serves the web UI and the API, e.g.
// "/api/v1/rules", "/api/v1/alerts", "/api/v1/notifiers" and "/-/reload".
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	return endpoint, nil
}

// Install the default wait before user options so they can replace or extend it.
func moduleOptions(opts ...testcontainers.ContainerCustomizer) []testcontainers.ContainerCustomizer {
	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, len(opts)+3)
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.CustomizeRequestOption(func(req *testcontainers.GenericContainerRequest) error {
			req.WaitingFor = wait.ForNop(waitUntilReady)
			return nil
		}),
	)
	moduleOpts = append(moduleOpts, opts...)
	return append(moduleOpts, vmflag.ValidateArgs(validateFlags))
}

// A named container may be reused without running any creation callbacks.
// Choose the probe from the command and environment Docker actually started.
func waitUntilReady(ctx context.Context, target wait.StrategyTarget) error {
	inspect, err := target.Inspect(ctx)
	if err != nil {
		return fmt.Errorf("inspect vmalert configuration: %w", err)
	}
	var req testcontainers.GenericContainerRequest
	req.Cmd = inspect.Args
	req.Env = vmflag.EnvMap(inspect.Config.Env)
	return modeWait(&req).WaitUntilReady(ctx, target)
}

func modeWait(req *testcontainers.GenericContainerRequest) wait.Strategy {
	switch {
	case vmopt.DryRunEnabled(req):
		return wait.ForAll(vmopt.DryRunWait).WithDeadline(time.Minute)
	case vmflag.ScalarValue(req, replayTimeFromFlag) != "":
		return replayWait
	default:
		return wait.ForAll(vmnode.HealthWait(httpPort)).WithDeadline(time.Minute)
	}
}

func validateFlags(req *testcontainers.GenericContainerRequest) error {
	switch {
	case vmopt.DryRunEnabled(req):
		if !vmflag.HasValue(req, ruleFlag) {
			return errors.New("dry run requires at least one rule file: use WithRules or WithRuleFiles")
		}
	case vmflag.ScalarValue(req, datasourceURLFlag) == "":
		return errors.New("datasource URL is required: use WithDatasourceURL")
	case vmflag.ScalarValue(req, replayTimeFromFlag) != "":
		if vmflag.ScalarValue(req, remoteWriteURLFlag) == "" {
			return errors.New("replay requires a remote write URL: use WithRemoteWriteURL")
		}
	default:
		if vmflag.RequestBoolEnabled(req, notifierBlackholeFlag) &&
			(vmflag.IsSet(req, notifierURLFlag) || vmflag.ScalarValue(req, notifierConfigFlag) != "") {
			return errors.New("notifier blackhole cannot be combined with a notifier URL or config")
		}
	}

	return nil
}
