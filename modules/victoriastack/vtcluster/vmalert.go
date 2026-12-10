package vtcluster

import (
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// WithVMAlertProxyURL sets the "-vmalert.proxyURL" flag of every vtselect node:
// vtselect forwards the requests that start with "/select/vmalert/", e.g.
// "/select/vmalert/api/v1/rules", to vmalert at this URL. The URL is resolved
// inside the vtselect containers, e.g. "http://vmalert:8880" with the network
// alias of a vmalert container attached to [Cluster.Network]. That container
// can be started after the cluster: vtselect connects to vmalert only when it
// forwards a request. The option returns an error if the URL is not an absolute
// http or https URL.
func WithVMAlertProxyURL(rawURL string) Option {
	return func(o *options) error {
		if err := vmopt.ValidateVMAlertProxyURL(rawURL); err != nil {
			return err
		}

		o.vtselectDefaults = append(o.vtselectDefaults, vmopt.WithVMAlertProxyURL(rawURL))
		return nil
	}
}
