package vmcluster

import (
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithVMAlertProxyURL sets the "-vmalert.proxyURL" flag of every vmselect
// node: vmselect forwards the alerting API requests, such as
// "/select/<tenant>/prometheus/api/v1/rules" and
// "/select/<tenant>/prometheus/api/v1/alerts", to vmalert at this URL, e.g.
// for Grafana alerting. The URL is resolved inside the vmselect containers,
// e.g. "http://vmalert:8880" with the network alias of a vmalert container
// attached to [Cluster.Network]. That container can be started after the
// cluster: vmselect connects to vmalert only when it forwards a request. The
// option returns an error if the URL is not an absolute http or https URL.
func WithVMAlertProxyURL(rawURL string) Option {
	return func(o *options) error {
		if err := vmopt.ValidateVMAlertProxyURL(rawURL); err != nil {
			return err
		}

		o.vmselectDefaults = append(o.vmselectDefaults, vmopt.WithVMAlertProxyURL(rawURL))
		return nil
	}
}
