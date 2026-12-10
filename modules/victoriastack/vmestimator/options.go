package vmestimator

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// options holds the settings collected from the module-specific [Option]s.
type options struct {
	vmopt.ConfigSource

	// storageNodes are the storage node URLs set with WithStorageNodes.
	storageNodes []string
}

// Satisfy the testcontainers.ContainerCustomizer interface
var _ testcontainers.ContainerCustomizer = Option(nil)

// Option is an option for the vmestimator container.
type Option func(*options) error

// Customize is a NOOP. It's defined to satisfy the testcontainers.ContainerCustomizer interface.
func (o Option) Customize(*testcontainers.GenericContainerRequest) error {
	// NOOP to satisfy interface.
	return nil
}

// WithConfig supplies the streams config read from r.
// See https://docs.victoriametrics.com/victoriametrics/vmestimator/ for the
// format. vmestimator parses the config strictly: an unknown field makes it
// exit at startup, and [Run] returns an error.
//
// The last [WithConfig] or [WithConfigFile] selects the streams config.
// A streams config cannot be combined with [WithStorageNodes].
//
// The first use reads r. Reusing the option copies the same contents.
func WithConfig(r io.Reader) Option {
	read := vmopt.ConfigReader("config", r)
	return func(o *options) error {
		return o.SetReader(read)
	}
}

// WithConfigFile works like [WithConfig], with the streams config taken from
// the file located at path on the host.
//
// Run checks that path points to a regular file before creating the container.
func WithConfigFile(path string) Option {
	return func(o *options) error {
		return o.SetFile(path)
	}
}

// WithStorageNodes starts vmestimator in selector mode: instead of
// estimating the cardinality of the data written to it, the container
// fetches the estimator state from the given storage nodes (other vmestimator
// containers running with a streams config) every time its metrics are
// read, and exposes their merged estimates. Series that were written to
// several storage nodes are counted once.
//
// The URLs are the base URLs of the storage nodes, with the scheme, e.g.
// "http://vmestimator-storage-0:8490" for a container with the
// "vmestimator-storage-0" network alias on the same Docker network. The
// option adds one "-storageNode" flag per URL, and no streams config is
// copied into the container. It can be used several times, to add more
// storage nodes.
//
// [Run] does not check that the storage nodes are reachable: the "/health"
// endpoint of a selector ignores them. A storage node that cannot be reached
// when the metrics are read, e.g. because of a wrong network alias, is
// skipped: its estimates are missing from "/metrics", and
// only the log of the selector says so. Start the storage node containers
// first, on the same Docker network as the selector.
//
// The option returns an error if no URL is given or if a URL is not an
// absolute http or https URL. It cannot be combined with [WithConfig] or
// [WithConfigFile]: [Run] returns an error in that case.
func WithStorageNodes(urls ...string) Option {
	return func(o *options) error {
		if len(urls) == 0 {
			return errors.New("at least one storage node URL is required")
		}

		for i, u := range urls {
			if err := vmopt.ValidateHTTPURL(fmt.Sprintf("storage node URL[%d]", i), u); err != nil {
				return err
			}
		}

		o.storageNodes = append(o.storageNodes, urls...)

		return nil
	}
}

// vmestimator exits at startup for positive deduplication intervals at or
// below minDeduplicationInterval.
const minDeduplicationInterval = 30 * time.Second

// WithDeduplicationInterval sets the "-deduplication.interval" flag:
// vmestimator drops the series it has already received during the interval
// before they reach the estimators, which saves CPU when the same series are
// written again and again, e.g. on every scrape. Deduplication is disabled by
// default and when d is 0.
//
// The option returns an error unless d is 0 or greater than 30s: vmestimator
// exits at startup with a positive interval of 30s or less. Keep the interval
// 3 to 5 times shorter than the shortest "interval" of the streams config.
// Otherwise the estimate of a series that is still being written can drop,
// because too few of its writes reach the estimators.
//
// The interval is not a sliding window: vmestimator forgets every series
// once per interval, at a time that depends on the series and not on when it
// was last received, so the same series written twice in a row can pass
// twice. The "vmestimator_deduplication_passed_total" and
// "vmestimator_deduplication_dropped_total" metrics on "/metrics" count the
// series that passed and the series that were dropped.
//
// With deduplication enabled, vmestimator allocates bloom filters that take
// up to 3% of the memory of the Docker host by default. To make them smaller,
// pass a flag such as "-deduplication.maxSizeBytes=16MB" with
// [testcontainers.WithCmdArgs].
func WithDeduplicationInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if d != 0 && d <= minDeduplicationInterval {
			return fmt.Errorf("deduplication interval must be 0 or greater than %s, got %s", minDeduplicationInterval, d)
		}

		return testcontainers.WithCmdArgs("-deduplication.interval=" + d.String())(req)
	}
}
