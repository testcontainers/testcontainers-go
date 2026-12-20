package vmauth

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// options holds the settings collected from the module-specific [Option]s.
type options struct {
	vmopt.ConfigSource

	// config is the auth config built with the typed options.
	config authConfig
}

// hasTypedConfig reports whether any of the typed config options was used.
func (o *options) hasTypedConfig() bool {
	return len(o.config.Users) > 0 || o.config.UnauthorizedUser != nil
}

// Satisfy the testcontainers.ContainerCustomizer interface
var _ testcontainers.ContainerCustomizer = Option(nil)

// Option is an option for the vmauth container.
type Option func(*options) error

// Customize is a NOOP. It's defined to satisfy the testcontainers.ContainerCustomizer interface.
func (o Option) Customize(*testcontainers.GenericContainerRequest) error {
	// NOOP to satisfy interface.
	return nil
}

// WithAuthConfig uses the raw vmauth auth config (YAML) read from r, for the
// features the typed options do not cover, such as routing by request path.
// See https://docs.victoriametrics.com/victoriametrics/vmauth/#auth-config
// for the format. vmauth replaces the "%{ENV_VAR}" placeholders of the config
// with the values of the container environment variables, which can be set
// with [testcontainers.WithEnv].
//
// The last [WithAuthConfig] or [WithAuthConfigFile] selects the raw config.
// Raw configs cannot be combined with [WithUser], [WithBearerToken] or
// [WithUnauthorizedUser].
//
// The first use reads r. Reusing the option copies the same contents.
func WithAuthConfig(r io.Reader) Option {
	read := vmopt.ConfigReader("auth config", r)
	return func(o *options) error {
		return o.SetReader(read)
	}
}

// WithAuthConfigFile works like [WithAuthConfig], with the auth config taken
// from the file located at path on the host.
//
// The option returns an error if path is empty, does not exist or is a
// directory.
func WithAuthConfigFile(path string) Option {
	return func(o *options) error {
		return o.SetFile(path)
	}
}

// WithUnauthorizedUser sets the "unauthorized_user" section of the auth
// config: vmauth proxies the requests without credentials, and the requests
// with credentials it does not know, to the given backend URLs. Without this
// option it answers them with 401 Unauthorized. See [WithUser] for the
// backend URLs.
//
// Each call replaces the backend URLs of the unauthorized user. Supply at
// least one absolute http or https URL.
func WithUnauthorizedUser(urlPrefix ...string) Option {
	return func(o *options) error {
		if err := validateURLPrefixes(urlPrefix); err != nil {
			return fmt.Errorf("unauthorized user: %w", err)
		}

		o.config.UnauthorizedUser = &userInfo{URLPrefix: slices.Clone(urlPrefix)}

		return nil
	}
}

// WithUser adds a basic-auth user. Requests go to the given HTTP or HTTPS
// backends, resolved from the container. vmauth appends the request path and
// balances requests across multiple backends. Credentials and URLs are literal,
// including any "%{ENV_VAR}" placeholders.
//
// The username must be nonempty and the "username:password" pair must be
// unique. With an empty password, the username also conflicts with an equal
// bearer token.
func WithUser(username, password string, urlPrefix ...string) Option {
	return func(o *options) error {
		if username == "" {
			return errors.New("user: username must not be empty")
		}

		return o.config.addUser(userInfo{
			Username:  username,
			Password:  password,
			URLPrefix: slices.Clone(urlPrefix),
		})
	}
}

// WithBearerToken routes requests with this bearer token to the given backends
// (see [WithUser]). vmauth also accepts the token as a basic-auth username
// with an empty password. The token must be nonempty and unique.
func WithBearerToken(token string, urlPrefix ...string) Option {
	return func(o *options) error {
		if token == "" {
			return errors.New("bearer token: token must not be empty")
		}

		return o.config.addUser(userInfo{
			BearerToken: token,
			URLPrefix:   slices.Clone(urlPrefix),
		})
	}
}

// WithDryRun sets the "-dryRun" flag: vmauth checks the auth config and
// exits, without proxying any request. Use it to validate an auth config in a
// test, e.g. the one of [WithAuthConfig] or [WithAuthConfigFile].
//
// The default wait checks the exit code and includes the last log line in
// the error if the check fails. [testcontainers.WithWaitStrategy] replaces
// that wait.
func WithDryRun() testcontainers.CustomizeRequestOption {
	return vmopt.WithDryRun()
}

// WithResponseTimeout sets the "-responseTimeout" flag: how long vmauth
// waits for the response of a backend, 5m by default. A backend that does not
// answer in time is handled like one that is down: vmauth tries the other
// backends of the user, if any, and then answers with an error such as 502
// Bad Gateway. The option returns an error if the timeout is not positive.
func WithResponseTimeout(d time.Duration) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if d <= 0 {
			return fmt.Errorf("response timeout must be positive, got %s", d)
		}

		return testcontainers.WithCmdArgs("-responseTimeout=" + d.String())(req)
	}
}

// WithRetryStatusCodes sets the "-retryStatusCodes" flag: the status codes
// of a backend response that make vmauth retry the request on the other
// backends of the same user, when the user has several backend URLs. See
// https://docs.victoriametrics.com/victoriametrics/vmauth/#load-balancing.
// By default vmauth returns the response of a backend whatever its status
// code, and only tries another backend when one does not answer. The users
// and URL maps that have a "retry_status_codes" field in the auth config use
// their own list instead. Each call replaces the previous list of codes.
//
// The option returns an error if no code is given, or if a code is not
// between 100 and 599.
func WithRetryStatusCodes(codes ...int) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if len(codes) == 0 {
			return errors.New("at least one retry status code is required")
		}

		values := make([]string, 0, len(codes))
		for _, code := range codes {
			if code < 100 || code > 599 {
				return fmt.Errorf("retry status code must be between 100 and 599, got %d", code)
			}

			values = append(values, strconv.Itoa(code))
		}

		req.Cmd = vmflag.Set(req.Cmd, "-retryStatusCodes", strings.Join(values, ","))
		return nil
	}
}
