package vtsingle

import (
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithVMAlertProxyURL sets the "-vmalert.proxyURL" flag: VictoriaTraces
// forwards the requests that start with "/select/vmalert/", e.g.
// "/select/vmalert/api/v1/rules", to vmalert at this URL. The URL is resolved
// inside the container, e.g. "http://vmalert:8880" with the network alias of
// a vmalert container on the same Docker network. The option returns an error
// if the URL is not an absolute http or https URL.
func WithVMAlertProxyURL(rawURL string) testcontainers.CustomizeRequestOption {
	return vmopt.WithVMAlertProxyURL(rawURL)
}
