package vmagent

import (
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

const remoteWriteLabelFlag = "remoteWrite.label"

// WithRemoteWriteURL forwards data to each of the given URLs.
// Pass the full Prometheus remote-write URL as seen from the agent container,
// e.g. "http://vmsingle:8428/api/v1/write".
func WithRemoteWriteURL(urls ...string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRemoteWriteURL(urls...)
}

// WithRemoteWriteLabels adds the given labels to every series that vmagent
// sends to the remote write URLs, scraped or pushed, with one
// "-remoteWrite.label" flag per label. A label value can contain commas: the
// option quotes it for the array flag. The option returns an error if a label
// name is empty or contains "=".
func WithRemoteWriteLabels(labels map[string]string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		args := make([]string, 0, len(labels))
		for _, name := range slices.Sorted(maps.Keys(labels)) {
			if name == "" || strings.Contains(name, "=") {
				return errors.New("remote write label: invalid label name " + strconv.Quote(name))
			}

			args = append(args, "-"+remoteWriteLabelFlag+"="+vmflag.QuoteArrayValue(name+"="+labels[name]))
		}

		return testcontainers.WithCmdArgs(args...)(req)
	}
}

// WithScrapeConfig copies the Prometheus-compatible scrape configuration read
// from r to "/etc/vmagent/scrape.yml" inside the container and sets the
// "-promscrape.config" flag, which enables scraping. The targets are resolved
// inside the container, where "localhost:8429" is vmagent itself.
//
// If vmagent cannot parse the configuration, or finds a field that it does
// not know, it exits at startup and Run returns an error: pass
// "-promscrape.config.strictParse=false" with [testcontainers.WithCmdArgs] to
// ignore unknown fields. The option returns an error if r is nil.
func WithScrapeConfig(r io.Reader) testcontainers.CustomizeRequestOption {
	return vmopt.WithScrapeConfig(scrapeConfigPath, r)
}

// WithScrapeConfigFile is [WithScrapeConfig] for a configuration file located
// at path on the host. The path must point to a regular file.
func WithScrapeConfigFile(path string) testcontainers.CustomizeRequestOption {
	return vmopt.WithScrapeConfigFile(scrapeConfigPath, path)
}

// WithDryRun sets the "-dryRun" flag: vmagent checks its configuration files
// (those of [WithScrapeConfig] and of the "-remoteWrite.relabelConfig",
// "-remoteWrite.urlRelabelConfig" and "-remoteWrite.streamAggr.config" flags)
// and exits without collecting or forwarding any data. Use it to validate
// configuration files in a test. A dry run needs no remote write URL.
//
// The default wait checks the exit code and includes the last log line in
// the error if the check fails. [testcontainers.WithWaitStrategy] replaces
// that wait.
func WithDryRun() testcontainers.CustomizeRequestOption {
	return vmopt.WithDryRun()
}

// requireRemoteWriteURL checks the final request before creating the container.
func requireRemoteWriteURL(req *testcontainers.GenericContainerRequest) error {
	if vmopt.ScrapeDryRunEnabled(req) {
		return nil
	}
	return vmopt.RequireRemoteWriteURL(req)
}
