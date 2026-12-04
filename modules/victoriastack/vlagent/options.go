package vlagent

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithRemoteWriteURL forwards data to each of the given URLs.
// Use "/insert/native" for one tenant or "/insert/multitenant/native"
// to preserve the incoming tenant. The default format is VictoriaLogs native.
func WithRemoteWriteURL(urls ...string) testcontainers.CustomizeRequestOption {
	return vmopt.WithRemoteWriteURL(urls...)
}
