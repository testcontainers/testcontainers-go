package vmanomaly

import (
	"errors"
	"io"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const (
	// eulaFlag is the boolean flag that accepts the VictoriaMetrics
	// Enterprise Solution Agreement (ESA).
	eulaFlag = "eula"

	// licenseFlag and licenseFileFlag are the deprecated license flags. A
	// non-empty value implies the acceptance of the ESA; vmanomaly does not
	// verify the license.
	licenseFlag     = "license"
	licenseFileFlag = "licenseFile"

	// licenseFileEnv is the environment variable that holds the default
	// value of the "--licenseFile" flag.
	licenseFileEnv = "VM_LICENSE_FILE"
)

// errESANotAccepted is returned by [Run] when the ESA is not accepted.
var errESANotAccepted = errors.New("vmanomaly requires accepting the VictoriaMetrics Enterprise Solution Agreement (https://victoriametrics.com/legal/esa/): use WithAcceptEULA")

// options holds the settings collected from the module-specific [Option]s.
type options struct {
	vmopt.ConfigSource
}

// Satisfy the testcontainers.ContainerCustomizer interface
var _ testcontainers.ContainerCustomizer = Option(nil)

// Option is an option for the vmanomaly container.
type Option func(*options) error

// Customize is a NOOP. It's defined to satisfy the testcontainers.ContainerCustomizer interface.
func (o Option) Customize(*testcontainers.GenericContainerRequest) error {
	// NOOP to satisfy interface.
	return nil
}

// WithAcceptEULA accepts the VictoriaMetrics Enterprise Solution Agreement
// (ESA), available at https://victoriametrics.com/legal/esa/, by passing the
// "--eula" flag to vmanomaly. vmanomaly requires acceptance of the ESA to start.
//
// By using this option you confirm that you have read the ESA and that you
// accept its terms. The module never accepts the ESA on your behalf: without
// this option, or one of the other forms of acceptance listed in the
// documentation of [Run], starting the service fails. [WithDryRun] only
// validates the configuration and does not require acceptance.
func WithAcceptEULA() testcontainers.CustomizeRequestOption {
	return testcontainers.WithCmdArgs("--" + eulaFlag)
}

// WithDryRun validates the merged configuration and exits without starting
// the service. This mode does not require ESA acceptance. Run checks the
// exit code unless a custom wait strategy replaces the default.
func WithDryRun() testcontainers.CustomizeRequestOption {
	return testcontainers.WithCmdArgs("--dryRun")
}

func isDryRun(req *testcontainers.GenericContainerRequest) bool {
	return vmflag.BoolEnabled(req.Cmd, "dryRun")
}

// WithConfig supplies the vmanomaly config read from r. See
// https://docs.victoriametrics.com/anomaly-detection/components/ for the format. The config is copied as is, so the "$VAR" and "$QUERY_KEY"
// placeholders of the writer "metric_format" reach vmanomaly unchanged. If
// the config is not valid, vmanomaly exits at startup and [Run] returns an
// error.
//
// The last [WithConfig] or [WithConfigFile] selects the config. Run returns
// an error before creating the container if r is nil.
//
// The first use reads r. Reusing the option copies the same contents.
func WithConfig(r io.Reader) Option {
	read := vmopt.ConfigReader("config", r)
	return func(o *options) error {
		return o.SetReader(read)
	}
}

// WithConfigFile works like [WithConfig], with the config taken from the file
// located at path on the host. The file is copied with the 0644 mode, so
// vmanomaly, which does not run as root, can read it whatever the mode of the
// host file.
//
// [Run] checks that path points to a regular file before creating the container.
func WithConfigFile(path string) Option {
	return func(o *options) error {
		return o.SetFile(path)
	}
}

// validateESA runs after all the user options. It checks that the ESA is
// accepted in the final container request, so Run fails before creating a
// container that would exit at startup.
func validateESA(req *testcontainers.GenericContainerRequest) error {
	if !isDryRun(req) && !esaAccepted(req) {
		return errESANotAccepted
	}

	return nil
}

// esaAccepted reports whether req accepts the ESA in one of the forms that
// vmanomaly documents: the "--eula" boolean flag is enabled (vmanomaly takes
// it in the style of the Go flag package, with one or two dashes and an
// optional "=value", and the last occurrence wins), or the deprecated
// "--license" or "--licenseFile" flag has a non-empty value (the last
// occurrence wins), or the "VM_LICENSE_FILE" environment variable has one.
// The variable is only the default value of "--licenseFile": an explicit
// "--licenseFile" flag, even an empty one, overrides it.
//
// The aliases of these flags that vmanomaly accepts but does not document,
// such as "--license-file", are not recognized.
func esaAccepted(req *testcontainers.GenericContainerRequest) bool {
	if vmflag.BoolEnabled(req.Cmd, eulaFlag) {
		return true
	}

	for _, name := range []string{licenseFlag, licenseFileFlag} {
		if v, ok := vmflag.Last(req.Cmd, name); ok && v != "" {
			return true
		}
	}

	if _, ok := vmflag.Last(req.Cmd, licenseFileFlag); ok {
		return false
	}

	return req.Env[licenseFileEnv] != ""
}
