package vmsingle

import (
	"io"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithRetentionPeriod sets the "-retentionPeriod" flag, e.g. "1d", "2w" or
// "1y". The value is a number with an optional suffix (s, h, d, w, M, y); a
// number without a suffix is a number of months. The upstream default is
// "1M" (one month) and the minimum is one day: with a smaller value
// VictoriaMetrics exits at startup. Samples with timestamps older than the
// retention period are dropped on ingestion, while the ingestion request
// still succeeds. The option returns an error if the period is empty.
func WithRetentionPeriod(period string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRetentionPeriod(period)
}

// WithLatencyOffset sets the "-search.latencyOffset" flag: "/api/v1/query"
// and "/api/v1/query_range" hide the samples newer than now-d. The upstream
// default is 30s; use 0 to stop hiding the freshly ingested samples. The
// option returns an error if d is negative.
func WithLatencyOffset(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithLatencyOffset(d)
}

// WithDedupMinScrapeInterval sets the "-dedup.minScrapeInterval" flag:
// VictoriaMetrics keeps only the last sample of each series in every
// interval of d. Zero, the upstream default, disables deduplication. The
// option returns an error if d is negative.
func WithDedupMinScrapeInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithDedupMinScrapeInterval(d)
}

// WithScrapeConfig copies the Prometheus-compatible scrape configuration read
// from r to "/etc/victoriametrics/scrape.yml" inside the container and sets
// the "-promscrape.config" flag, which enables scraping. The targets are
// resolved inside the container, where "localhost:8428" is VictoriaMetrics
// itself.
//
// If VictoriaMetrics cannot parse the configuration, or finds a field that it
// does not know, it exits at startup and [Run] returns an error: pass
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

// WithRelabelConfig copies the relabeling rules read from r to
// "/etc/victoriametrics/relabel.yml" inside the container and sets the
// "-relabelConfig" flag, which applies them to all the ingested samples. The
// rules are a list of Prometheus-compatible relabel_configs entries, with the
// VictoriaMetrics extensions, e.g.:
//
//	# Drop the samples that have the label env="dev".
//	- action: drop
//	  source_labels: [env]
//	  regex: dev
//
// See https://docs.victoriametrics.com/victoriametrics/relabeling/. If the
// rules are not valid, VictoriaMetrics exits at startup and [Run] returns an
// error: use [WithDryRun] to only check them. The option returns an error if
// r is nil.
func WithRelabelConfig(r io.Reader) testcontainers.CustomizeRequestOption {
	return vmopt.WithRelabelConfig(r)
}

// WithRelabelConfigFile is [WithRelabelConfig] for a rules file located at
// path on the host. The path must point to a regular file.
func WithRelabelConfigFile(path string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRelabelConfigFile(path)
}

// WithDryRun sets the "-dryRun" flag: VictoriaMetrics checks its
// configuration files (those of [WithScrapeConfig], [WithRelabelConfig] and
// the "-streamAggr.config" flag) and exits without serving any request. Use
// it to validate configuration files in a test.
//
// The default wait checks the exit code and includes the last log line in
// the error if the check fails. [testcontainers.WithWaitStrategy] replaces
// that wait.
func WithDryRun() testcontainers.CustomizeRequestOption {
	return vmopt.WithDryRun()
}

// WithDisableCache sets the "-search.disableCache" flag, which disables the
// caching of query responses. Use it when a test backfills samples with
// historical timestamps and queries them right away: single-node
// VictoriaMetrics resets the cache by itself after such samples are ingested,
// but this can take up to 5 seconds, and until then a cached response can
// miss them.
func WithDisableCache() testcontainers.CustomizeRequestOption {
	return vmopt.WithDisableCache()
}

// WithVMAlertProxyURL sets the "-vmalert.proxyURL" flag: VictoriaMetrics
// forwards the alerting API requests, such as "/api/v1/rules" and
// "/api/v1/alerts", to vmalert at this URL, e.g. for Grafana alerting. The
// URL is resolved inside the container, e.g. "http://vmalert:8880" with the
// network alias of a vmalert container on the same Docker network. The
// option returns an error if the URL is not an absolute http or https URL.
func WithVMAlertProxyURL(rawURL string) testcontainers.CustomizeRequestOption {
	return vmopt.WithVMAlertProxyURL(rawURL)
}
