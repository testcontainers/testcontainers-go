package vmstorage

import (
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithRetentionPeriod sets the "-retentionPeriod" flag, e.g. "1d", "2w" or
// "1y". The value is a number with an optional suffix (s, h, d, w, M, y); a
// number without a suffix is a number of months. The upstream default is
// "1M" (one month) and the minimum is one day: with a smaller value vmstorage
// exits at startup. Samples with timestamps older than the retention period
// are dropped on ingestion, while the ingestion request still succeeds. The
// option returns an error if the period is empty.
func WithRetentionPeriod(period string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRetentionPeriod(period)
}

// WithDedupMinScrapeInterval sets the "-dedup.minScrapeInterval" flag:
// vmstorage keeps only the last sample of each series in every interval of
// d. It removes the other samples from the stored data during background
// merges. Set the same value on vmselect, which removes them from the query
// results in the meantime, as recommended upstream. Zero, the upstream
// default, disables deduplication. The option returns an error if d is
// negative. See
// https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/#deduplication.
func WithDedupMinScrapeInterval(d time.Duration) testcontainers.CustomizeRequestOption {
	return vmopt.WithDedupMinScrapeInterval(d)
}
