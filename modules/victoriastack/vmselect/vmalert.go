package vmselect

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithVMAlertProxyURL sets the "-vmalert.proxyURL" flag: vmselect forwards
// the alerting API requests, such as
// "/select/<tenant>/prometheus/api/v1/rules" and
// "/select/<tenant>/prometheus/api/v1/alerts", to vmalert at this URL, e.g.
// for Grafana alerting. The URL is resolved inside the container, e.g.
// "http://vmalert:8880" with the network alias of a vmalert container on the
// same Docker network. The option returns an error if the URL is not an
// absolute http or https URL.
func WithVMAlertProxyURL(rawURL string) testcontainers.CustomizeRequestOption {
	return vmopt.WithVMAlertProxyURL(rawURL)
}
