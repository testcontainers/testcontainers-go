package vtagent

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithRemoteWriteURL forwards data to each of the given URLs.
// For VictoriaTraces, use "/insert/opentelemetry/v1/traces". The agent sets
// the tenant with its remote-write headers.
func WithRemoteWriteURL(urls ...string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRemoteWriteURL(urls...)
}
