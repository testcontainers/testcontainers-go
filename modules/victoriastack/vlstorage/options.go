package vlstorage

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithRetentionPeriod sets the "-retentionPeriod" flag, e.g. "1d", "2w" or
// "1y". The value is a number with an optional suffix (s, h, d, w, M, y); a
// number without a suffix is a number of months. The upstream default is "7d"
// and the minimum is one day: with a smaller value VictoriaLogs exits at
// startup. Logs with timestamps older than the retention period are dropped
// on ingestion, while the ingestion request still succeeds. The option
// returns an error if the period is empty.
func WithRetentionPeriod(period string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRetentionPeriod(period)
}
