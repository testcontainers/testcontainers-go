package alertmanager

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// Satisfy the testcontainers.ContainerCustomizer interface
var _ testcontainers.ContainerCustomizer = Option(nil)

// Option is an option for the Alertmanager container.
type Option func(*vmopt.ConfigSource) error

// Customize is a NOOP. It's defined to satisfy the testcontainers.ContainerCustomizer interface.
func (o Option) Customize(*testcontainers.GenericContainerRequest) error {
	// NOOP to satisfy interface.
	return nil
}

// WithConfig uses the Alertmanager configuration (YAML) read from r instead
// of the default one. See
// https://prometheus.io/docs/alerting/latest/configuration/ for the format.
// Copy the files that the configuration refers to, such as templates, into
// the container with [testcontainers.WithFiles].
//
// The last of WithConfig, [WithConfigFile] and [WithWebhookURL] supplies the
// configuration. A nil reader returns an error. A configuration that
// Alertmanager rejects makes it exit on startup, and [Run] returns an error.
//
// The first use reads r. Reusing the option copies the same contents.
func WithConfig(r io.Reader) Option {
	read := vmopt.ConfigReader("config", r)
	return func(o *vmopt.ConfigSource) error {
		return o.SetReader(read)
	}
}

// WithConfigFile is [WithConfig] for a configuration file located at path
// on the host.
//
// [Run] returns an error, before creating the container, if path is empty,
// does not exist or does not name a regular file.
func WithConfigFile(path string) Option {
	return func(o *vmopt.ConfigSource) error {
		return o.SetFile(path)
	}
}

// WithWebhookURL generates a configuration that routes every alert to a
// single receiver, named [WebhookReceiver], which posts the notifications to
// the webhook at url. Alertmanager supplies its default notification timings
// and webhook settings. Use [WithConfig] to customize them.
//
// The URL is resolved inside the container: use the network alias of a
// container on the same Docker network or, for a server on the host,
// [testcontainers.HostInternal] together with
// [testcontainers.WithHostPortAccess].
//
// [Run] returns an error, before creating the container, if the URL is not
// an absolute http or https URL. A later configuration option replaces this one.
func WithWebhookURL(url string) Option {
	return func(o *vmopt.ConfigSource) error {
		if err := vmopt.ValidateHTTPURL("webhook URL", url); err != nil {
			return err
		}

		return o.SetReader(func() (io.Reader, error) {
			data, err := json.Marshal(webhookConfigFor(url))
			return bytes.NewReader(data), err
		})
	}
}

// WithExternalURL sets the "--web.external-url" flag: the URL at which the
// users reach Alertmanager, e.g. through a reverse proxy. Alertmanager uses the URL in links
// back to itself and in the "externalURL" field of webhook notifications.
// An external URL is resolved by clients.
//
// By default Alertmanager also serves its HTTP endpoints under the path of
// this URL. [Run] and the container endpoints use the resulting prefix.
//
// The option returns an error if the URL is not an absolute http or https
// URL. Repeated calls replace the earlier value.
func WithExternalURL(url string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if err := vmopt.ValidateHTTPURL("external URL", url); err != nil {
			return err
		}

		req.Cmd = vmflag.Set(req.Cmd, "--"+externalURLFlag, url)
		return nil
	}
}

// WithDataRetention sets the "--data.retention" flag: how long Alertmanager
// keeps the data of the silences and of the notification log. The default is
// 120h.
//
// The option returns an error if d is not positive. Repeated calls replace
// the earlier value.
func WithDataRetention(d time.Duration) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if d <= 0 {
			return fmt.Errorf("data retention must be positive, got %s", d)
		}

		req.Cmd = vmflag.Set(req.Cmd, "--"+dataRetentionFlag, d.String())
		return nil
	}
}
