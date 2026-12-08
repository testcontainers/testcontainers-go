// Package alertmanager provides a Testcontainers module for the Prometheus
// Alertmanager, which receives the alerts sent by vmalert (or any other
// Alertmanager-compatible client), groups and deduplicates them, and routes
// notifications to receivers such as webhooks.
package alertmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// httpPort is the port of the Alertmanager HTTP server, serving the API
	// and the web UI.
	httpPort = "9093/tcp"

	// configPath is the path inside the container where the configuration
	// file is copied to. It is the path used by the image default command.
	configPath = "/etc/alertmanager/alertmanager.yml"

	configFileFlag    = "config.file"
	storagePathFlag   = "storage.path"
	dataRetentionFlag = "data.retention"
	externalURLFlag   = "web.external-url"
	routePrefixFlag   = "web.route-prefix"
)

// Container represents the Alertmanager container type used in the module.
type Container struct {
	testcontainers.Container
}

// Run starts Alertmanager on port 9093 and waits for "/-/ready".
//
// With no options, the image supplies its command and config.
// [WithWebhookURL], [WithConfig] and [WithConfigFile] install a configuration at
// "/etc/alertmanager/alertmanager.yml" and point "--config.file" at it.
//
// The module's options use the official image's config and storage paths.
// A custom command can supply its own paths.
// The wait and API methods follow the route prefix served by the container.
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error) {
	settings := vmopt.NewConfigSource("config")
	for _, opt := range opts {
		if o, ok := opt.(Option); ok {
			if err := o(&settings); err != nil {
				return nil, fmt.Errorf("run alertmanager: %w", err)
			}
		}
	}

	moduleOpts := make([]testcontainers.ContainerCustomizer, 0, 4+len(opts))
	moduleOpts = append(moduleOpts,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(wait.ForNop(func(ctx context.Context, target wait.StrategyTarget) error {
			prefix, err := routePrefix(ctx, target)
			if err != nil {
				return err
			}
			ready := vmopt.LastLogLineWait{Strategy: wait.ForHTTP(prefix + "/-/ready").
				WithPort(httpPort).WithStatusCodeMatcher(func(status int) bool { return status == http.StatusOK })}
			return ready.WaitUntilReady(ctx, target)
		})),
	)
	if settings.IsSet() {
		moduleOpts = append(moduleOpts, testcontainers.WithFiles(settings.Apply(configPath)))
	}
	moduleOpts = append(moduleOpts, opts...)
	moduleOpts = append(moduleOpts, vmflag.AfterConfig(func(req *testcontainers.GenericContainerRequest) error {
		args := vmflag.Args(req)
		configFile, hasConfig := vmflag.Last(args, configFileFlag)
		if settings.IsSet() && hasConfig && configFile != configPath {
			return fmt.Errorf("--%s=%s overrides the configuration of WithConfig, WithConfigFile or WithWebhookURL, which is copied to %s", configFileFlag, configFile, configPath)
		}
		_, hasRetention := vmflag.Last(args, dataRetentionFlag)
		_, hasExternalURL := vmflag.Last(args, externalURLFlag)
		if settings.IsSet() || hasRetention || hasExternalURL {
			// Supplying flags replaces the image CMD, including its config and volume paths.
			var defaults []string
			if !hasConfig {
				defaults = append(defaults, "--"+configFileFlag+"="+configPath)
			}
			if _, ok := vmflag.Last(args, storagePathFlag); !ok {
				defaults = append(defaults, "--"+storagePathFlag+"=/alertmanager")
			}
			req.Cmd = append(defaults, req.Cmd...)
		}
		return nil
	}))

	ctr, err := testcontainers.Run(ctx, img, moduleOpts...)
	var c *Container
	if ctr != nil {
		c = &Container{Container: ctr}
	}

	if err != nil {
		return c, fmt.Errorf("run alertmanager: %w", err)
	}

	return c, nil
}

// Read the actual command so image defaults and named-container reuse are honored.
func routePrefix(ctx context.Context, target wait.StrategyTarget) (string, error) {
	info, err := target.Inspect(ctx)
	if err != nil {
		return "", fmt.Errorf("inspect Alertmanager route prefix: %w", err)
	}
	prefix, _ := vmflag.Last(info.Args, routePrefixFlag)
	if prefix == "" {
		externalURL, _ := vmflag.Last(info.Args, externalURLFlag)
		if u, err := url.Parse(externalURL); err == nil {
			prefix = u.Path
		}
	}
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return "", nil
	}
	return (&url.URL{Path: "/" + prefix}).EscapedPath(), nil
}

// HTTPEndpoint returns the base URL of the Alertmanager HTTP server, in the
// form "http://host:port[/route-prefix]". It serves the web UI and the API, e.g.
// "/api/v2/alerts" (GET lists the alerts, POST pushes new ones),
// "/api/v2/silences", "/api/v2/status" and "/-/reload", which reloads the
// configuration file on a POST request.
func (c *Container) HTTPEndpoint(ctx context.Context) (string, error) {
	endpoint, err := c.PortEndpoint(ctx, httpPort, "http")
	if err != nil {
		return "", fmt.Errorf("http endpoint: %w", err)
	}

	prefix, err := routePrefix(ctx, c.Container)
	if err != nil {
		return "", err
	}
	return endpoint + prefix, nil
}

// AlertState is the state of an alert in Alertmanager.
type AlertState string

// The alert states reported by the Alertmanager API.
const (
	// AlertStateUnprocessed is the state of an alert received but not yet
	// processed.
	AlertStateUnprocessed AlertState = "unprocessed"
	// AlertStateActive is the state of an alert that is neither silenced nor
	// inhibited.
	AlertStateActive AlertState = "active"
	// AlertStateSuppressed is the state of an alert that is silenced or
	// inhibited.
	AlertStateSuppressed AlertState = "suppressed"
)

// Alert is an alert as returned by the "/api/v2/alerts" endpoint of
// Alertmanager.
type Alert struct {
	// Labels identify the alert, e.g. "alertname".
	Labels map[string]string `json:"labels"`
	// Annotations hold additional information, e.g. "summary".
	Annotations map[string]string `json:"annotations"`
	// StartsAt is when the alert started firing.
	StartsAt time.Time `json:"startsAt"`
	// EndsAt is when the alert is considered resolved: it is in the future as
	// long as the alert fires.
	EndsAt time.Time `json:"endsAt"`
	// UpdatedAt is when the alert was last received.
	UpdatedAt time.Time `json:"updatedAt"`
	// GeneratorURL links to the entity that sent the alert, e.g. the vmalert
	// rule.
	GeneratorURL string `json:"generatorURL"`
	// Fingerprint uniquely identifies the alert by its labels.
	Fingerprint string `json:"fingerprint"`
	// Status is the processing status of the alert.
	Status AlertStatus `json:"status"`
	// Receivers are the receivers the alert is routed to.
	Receivers []Receiver `json:"receivers"`
}

// AlertStatus is the processing status of an [Alert].
type AlertStatus struct {
	// State is the state of the alert.
	State AlertState `json:"state"`
	// SilencedBy holds the IDs of the silences matching the alert.
	SilencedBy []string `json:"silencedBy"`
	// InhibitedBy holds the fingerprints of the alerts inhibiting the alert.
	InhibitedBy []string `json:"inhibitedBy"`
}

// Receiver is a receiver an [Alert] is routed to.
type Receiver struct {
	// Name is the name of the receiver in the configuration.
	Name string `json:"name"`
}

// Alerts returns the alerts that Alertmanager has received and that are not
// resolved, read from the "/api/v2/alerts" endpoint: the active, the
// suppressed and the unprocessed ones. The endpoint does not report the
// muting by time intervals: an alert muted that way is returned as active.
//
// The senders push their alerts at their own pace, e.g. vmalert once it has
// evaluated its rules, so poll this method until the expected alerts are
// there. A response other than 200 is returned as an error.
func (c *Container) Alerts(ctx context.Context) ([]Alert, error) {
	endpoint, err := c.HTTPEndpoint(ctx)
	if err != nil {
		return nil, fmt.Errorf("alerts: %w", err)
	}

	body, err := vmnode.Request(ctx, http.MethodGet, endpoint+"/api/v2/alerts")
	if err != nil {
		return nil, fmt.Errorf("alerts: %w", err)
	}
	defer body.Close()

	var alerts []Alert
	if err := json.NewDecoder(body).Decode(&alerts); err != nil {
		return nil, fmt.Errorf("alerts: decode response: %w", err)
	}

	return alerts, nil
}
