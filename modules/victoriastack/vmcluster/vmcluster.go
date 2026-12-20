// Package vmcluster provides a Testcontainers module for the cluster version of
// VictoriaMetrics, made of one or more vmstorage nodes, one or more vminsert
// nodes (ingestion) and one or more vmselect nodes (querying), all connected
// through a dedicated Docker network. For custom topologies, such as a
// multi-level cluster setup, run the components one by one with the vmstorage,
// vminsert and vmselect packages instead.
package vmcluster

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

const (
	// vmstorageHTTPPort is the HTTP port of vmstorage (health, metrics, force flush).
	vmstorageHTTPPort = "8482/tcp"
	// vmstorageInsertPort is the vmstorage port accepting connections from vminsert.
	vmstorageInsertPort = "8400"
	// vmstorageSelectPort is the vmstorage port accepting connections from vmselect.
	vmstorageSelectPort = "8401"

	// vminsertPort is the HTTP port number of vminsert.
	vminsertPort = "8480"
	// vminsertHTTPPort is the HTTP port of vminsert.
	vminsertHTTPPort = vminsertPort + "/tcp"
	// vmselectPort is the HTTP port number of vmselect.
	vmselectPort = "8481"
	// vmselectHTTPPort is the HTTP port of vmselect.
	vmselectHTTPPort = vmselectPort + "/tcp"

	// vmstorageAliasPrefix is the prefix of the network aliases of the vmstorage
	// nodes: vmstorage-0, vmstorage-1, ...
	vmstorageAliasPrefix = "vmstorage-"
	// vminsertAlias is the network alias shared by all the vminsert nodes,
	// which also have their own aliases: vminsert-0, vminsert-1, ...
	vminsertAlias = "vminsert"
	// vmselectAlias is the network alias shared by all the vmselect nodes,
	// which also have their own aliases: vmselect-0, vmselect-1, ...
	vmselectAlias = "vmselect"
)

// Cluster represents a running VictoriaMetrics cluster: one or more vmstorage
// containers, one or more vminsert containers and one or more vmselect
// containers, connected through a dedicated Docker network. Create it with
// [Run]: the zero value is not usable.
//
// A Cluster is not a [testcontainers.Container]: remove it with
// [Cluster.Terminate], not with [testcontainers.CleanupContainer].
type Cluster struct {
	nodes *cluster.Cluster
}

// Run creates a VictoriaMetrics cluster from the given vmstorage, vminsert and
// vmselect images, e.g. "victoriametrics/vmstorage:v1.158.0-cluster",
// "victoriametrics/vminsert:v1.158.0-cluster" and
// "victoriametrics/vmselect:v1.158.0-cluster".
//
// Run creates a Docker network and starts the vmstorage nodes on it, and then
// the vminsert nodes and the vmselect nodes: the two roles concurrently, the
// nodes of each role one at a time. The network aliases of the nodes are
// "vmstorage-0", "vmstorage-1", ..., "vminsert-0", "vminsert-1", ... and
// "vmselect-0", "vmselect-1", ...; the vminsert nodes also share the alias
// "vminsert", and the vmselect nodes the alias "vmselect". Every vminsert and
// vmselect node gets a "-storageNode" flag that lists all the vmstorage
// nodes.
//
// Every node is ready when its "/health" endpoint returns 200. vminsert and
// vmselect answer it before they can reach the vmstorage nodes, so Run also
// waits until the "/metrics" page of every vminsert node shows that the node
// has connected to all of its configured storage nodes, and until the labels
// API of every vmselect node ("/select/0/prometheus/api/v1/labels") returns
// a successful, non-partial response. The cluster can then ingest and query data.
//
// The module sets its flags before it applies the customizers of a role. So a
// flag passed with [testcontainers.WithCmdArgs] in [WithVMStorageCustomizers],
// [WithVMInsertCustomizers] or [WithVMSelectCustomizers] comes after the flags
// of the module: for a scalar flag the last value wins, while the values of
// "-storageNode" add up. [testcontainers.WithCmd] replaces the flags set
// before it, including the "-storageNode" flag of the module.
//
// Insert and select customizers can run concurrently. Create a separate
// stateful wait strategy, such as wait.ForLog, for each role.
//
// Run rejects an invalid option of this package, and an empty image, before
// it creates anything. If any later step fails, Run attempts to remove every
// resource it created. If resources remain, Run returns a partial cluster
// alongside the error so the caller can retry [Cluster.Terminate].
// Cluster nodes own their containers and reject [testcontainers.WithReuseByName].
func Run(ctx context.Context, vmstorageImg, vminsertImg, vmselectImg string, opts ...Option) (*Cluster, error) {
	settings := defaultOptions()
	for _, opt := range opts {
		if err := opt(&settings); err != nil {
			return nil, fmt.Errorf("run vmcluster: %w", err)
		}
	}

	if err := settings.validate(); err != nil {
		return nil, fmt.Errorf("run vmcluster: %w", err)
	}

	nodes, err := cluster.Run(ctx, clusterSpec(vmstorageImg, vminsertImg, vmselectImg, &settings))
	var c *Cluster
	if nodes != nil {
		c = &Cluster{nodes: nodes}
	}
	if err != nil {
		return c, fmt.Errorf("run vmcluster: %w", err)
	}
	return c, nil
}

// clusterSpec describes the containers of the cluster.
func clusterSpec(vmstorageImg, vminsertImg, vmselectImg string, settings *options) cluster.Spec {
	storages := make([]cluster.Component, settings.storageNodes)
	insertNodes := make([]string, settings.storageNodes)
	selectNodes := make([]string, settings.storageNodes)
	for i := range settings.storageNodes {
		alias := vmstorageAliasPrefix + strconv.Itoa(i)
		insertNodes[i] = alias + ":" + vmstorageInsertPort
		selectNodes[i] = alias + ":" + vmstorageSelectPort
		storages[i] = cluster.Component{Alias: alias, Image: vmstorageImg, Customizers: vmstorageCustomizers(settings)}
	}

	return cluster.Spec{
		Storages: storages,
		Inserts: cluster.Frontends(vminsertAlias, vminsertImg, settings.insertNodes, func() []testcontainers.ContainerCustomizer {
			return vminsertCustomizers(insertNodes, settings)
		}),
		Selects: cluster.Frontends(vmselectAlias, vmselectImg, settings.selectNodes, func() []testcontainers.ContainerCustomizer {
			return vmselectCustomizers(selectNodes, settings)
		}),
	}
}

// vmstorageCustomizers returns the customizers of a vmstorage node. The
// cluster package attaches the node to the cluster network before applying
// them.
func vmstorageCustomizers(settings *options) []testcontainers.ContainerCustomizer {
	customizers := make([]testcontainers.ContainerCustomizer, 0, 3+len(settings.vmstorageDefaults)+len(settings.vmstorageCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(vmstorageHTTPPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(vmstorageHTTPPort)),
	)
	customizers = append(customizers, settings.vmstorageDefaults...)

	if settings.dedupMinScrapeInterval != nil {
		customizers = append(customizers, testcontainers.WithCmdArgs("-dedup.minScrapeInterval="+settings.dedupMinScrapeInterval.String()))
	}

	return append(customizers, settings.vmstorageCustomizers...)
}

// vminsertCustomizers returns the customizers of a vminsert node. They are
// built for each node, so that every node has a readiness probe of its own.
func vminsertCustomizers(storageNodes []string, settings *options) []testcontainers.ContainerCustomizer {
	args := []string{"-storageNode=" + strings.Join(storageNodes, ",")}
	if settings.replicationFactor != 0 {
		args = append(args, "-replicationFactor="+strconv.Itoa(settings.replicationFactor))
	}

	// vminsert reports healthy before it connects to vmstorage, and inserts
	// block while no vmstorage node is reachable. So also wait until it has
	// connected to every vmstorage node.
	reachableWait := vmnode.StorageNodesReachableWait(vminsertHTTPPort)

	customizers := make([]testcontainers.ContainerCustomizer, 0, 4+len(settings.vminsertDefaults)+len(settings.vminsertCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(vminsertHTTPPort),
		testcontainers.WithCmdArgs(args...),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(vminsertHTTPPort), reachableWait),
	)
	customizers = append(customizers, settings.vminsertDefaults...)
	customizers = append(customizers, settings.vminsertCustomizers...)

	return append(customizers, cluster.RequireStorageNodes)
}

// vmselectCustomizers returns the customizers of a vmselect node. They are
// built for each node, so that every node has a readiness probe of its own.
func vmselectCustomizers(storageNodes []string, settings *options) []testcontainers.ContainerCustomizer {
	args := []string{"-storageNode=" + strings.Join(storageNodes, ",")}
	if settings.replicationFactor != 0 {
		args = append(args, "-replicationFactor="+strconv.Itoa(settings.replicationFactor))
	}
	if settings.dedupMinScrapeInterval != nil {
		args = append(args, "-dedup.minScrapeInterval="+settings.dedupMinScrapeInterval.String())
	}

	// vmselect reports healthy before it connects to vmstorage, while the
	// labels API fails, or returns a partial response, until the vmstorage
	// nodes are reachable. With -replicationFactor=rf, up to rf-1 unreachable
	// nodes still give a complete response.
	labelsWait := vmnode.CompleteLabelsWait(vmselectHTTPPort)

	customizers := make([]testcontainers.ContainerCustomizer, 0, 4+len(settings.vmselectDefaults)+len(settings.vmselectCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(vmselectHTTPPort),
		testcontainers.WithCmdArgs(args...),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(vmselectHTTPPort), labelsWait),
	)
	customizers = append(customizers, settings.vmselectDefaults...)
	customizers = append(customizers, settings.vmselectCustomizers...)

	return append(customizers, cluster.RequireStorageNodes)
}

// Terminate stops and removes the vmselect, vminsert and vmstorage containers,
// in this order, and then removes the network of the cluster. It is safe to
// call Terminate on a nil cluster or more than once.
//
// A terminated cluster has no container and no network: the methods that
// return them give nil or an empty slice, and [Cluster.InsertURL],
// [Cluster.RemoteWriteURL], [Cluster.SelectURL] and [Cluster.ForceFlush]
// return an error.
func (c *Cluster) Terminate(ctx context.Context, opts ...testcontainers.TerminateOption) error {
	if c == nil {
		return nil
	}

	return c.nodes.Terminate(ctx, opts...)
}

// VMStorages returns the vmstorage containers, in the order of their network
// aliases ("vmstorage-0", "vmstorage-1", ...).
func (c *Cluster) VMStorages() []testcontainers.Container {
	return cluster.Containers(c.nodes.Storages())
}

// VMInsert returns the first vminsert container ("vminsert-0"), the one that
// [Cluster.InsertURL] and [Cluster.RemoteWriteURL] point to. See
// [Cluster.VMInserts] for all of them.
func (c *Cluster) VMInsert() testcontainers.Container {
	return c.nodes.Insert()
}

// VMInserts returns the vminsert containers, in the order of their network
// aliases ("vminsert-0", "vminsert-1", ...). See [WithInsertNodes].
func (c *Cluster) VMInserts() []testcontainers.Container {
	return cluster.Containers(c.nodes.Inserts())
}

// VMSelect returns the first vmselect container ("vmselect-0"), the one that
// [Cluster.SelectURL] points to. See [Cluster.VMSelects] for all of them.
func (c *Cluster) VMSelect() testcontainers.Container {
	return c.nodes.Select()
}

// VMSelects returns the vmselect containers, in the order of their network
// aliases ("vmselect-0", "vmselect-1", ...). See [WithSelectNodes].
func (c *Cluster) VMSelects() []testcontainers.Container {
	return cluster.Containers(c.nodes.Selects())
}

// Network returns the Docker network the cluster containers are attached to.
// Attach other containers to it (e.g. with [network.WithNetwork]) to reach
// the cluster through [Cluster.InternalInsertURL] and
// [Cluster.InternalSelectURL].
//
// [network.WithNetwork]: https://pkg.go.dev/github.com/testcontainers/testcontainers-go/network#WithNetwork
func (c *Cluster) Network() *testcontainers.DockerNetwork {
	return c.nodes.Network()
}

// InsertURL returns the base URL of the Prometheus API of the first vminsert
// node (see [Cluster.VMInsert]) for the given tenant, as reachable from the
// host, in the form "http://host:port/insert/<tenant>/prometheus". Append the
// path of an ingestion API to it, e.g. "/api/v1/import/prometheus" or
// "/api/v1/write".
//
// The tenant is "<accountID>:<projectID>", e.g. "1:2", or "<accountID>" for
// the project 0 of the account. With "multitenant", the tenant of each sample
// is taken from its "vm_account_id" and "vm_project_id" labels. If tenant is
// empty, the URL has no tenant ("http://host:port/insert/prometheus") and
// the tenant is taken from the "AccountID" and "ProjectID" request headers.
// A missing label or header means 0. vminsert enables tenant headers by
// default ("-enableMultitenancyViaHeaders").
func (c *Cluster) InsertURL(ctx context.Context, tenant string) (string, error) {
	vminsert := c.nodes.Insert()
	if vminsert == nil {
		return "", errors.New("insert url: vminsert is not running")
	}

	endpoint, err := vminsert.PortEndpoint(ctx, vminsertHTTPPort, "http")
	if err != nil {
		return "", fmt.Errorf("insert url: %w", err)
	}

	return endpoint + "/insert" + vmnode.TenantPath(tenant), nil
}

// RemoteWriteURL returns the URL of the Prometheus remote write endpoint of
// the first vminsert node for the given tenant, as reachable from the host,
// in the form "http://host:port/insert/<tenant>/prometheus/api/v1/write".
// See [Cluster.InsertURL] for the forms of tenant.
func (c *Cluster) RemoteWriteURL(ctx context.Context, tenant string) (string, error) {
	insertURL, err := c.InsertURL(ctx, tenant)
	if err != nil {
		return "", fmt.Errorf("remote write url: %w", err)
	}

	return insertURL + "/api/v1/write", nil
}

// SelectURL returns the base URL of the Prometheus querying API of the first
// vmselect node (see [Cluster.VMSelect]) for the given tenant, as reachable
// from the host, in the form "http://host:port/select/<tenant>/prometheus".
// Append the path of a querying API to it, e.g. "/api/v1/query" or
// "/api/v1/export", or use it as the address of a Prometheus API client.
//
// The tenant has the forms described in [Cluster.InsertURL]. vmselect also
// enables tenant headers by default ("-enableMultitenancyViaHeaders").
//
// With "multitenant", a query reads all the tenants at once, and the series of
// the result get the "vm_account_id" and "vm_project_id" labels. Such a query
// can miss a tenant created after an earlier multitenant query: vmselect
// caches the list of tenants for 5 minutes
// ("-search.tenantCacheExpireDuration").
func (c *Cluster) SelectURL(ctx context.Context, tenant string) (string, error) {
	vmselect := c.nodes.Select()
	if vmselect == nil {
		return "", errors.New("select url: vmselect is not running")
	}

	endpoint, err := vmselect.PortEndpoint(ctx, vmselectHTTPPort, "http")
	if err != nil {
		return "", fmt.Errorf("select url: %w", err)
	}

	return endpoint + "/select" + vmnode.TenantPath(tenant), nil
}

// InternalInsertURL returns the base URL of the vminsert Prometheus API for
// the given tenant, as reachable from the containers attached to
// [Cluster.Network], in the form
// "http://vminsert:8480/insert/<tenant>/prometheus". Append the path of an
// ingestion API to it, e.g. "/api/v1/write" for the "-remoteWrite.url" flag
// of vmagent. See [Cluster.InsertURL] for the forms of tenant.
//
// The "vminsert" alias is shared by all the vminsert nodes: Docker resolves
// it to all of them, so clients that resolve it per connection spread their
// requests across the nodes.
func (c *Cluster) InternalInsertURL(tenant string) string {
	return "http://" + vminsertAlias + ":" + vminsertPort + "/insert" + vmnode.TenantPath(tenant)
}

// InternalSelectURL returns the base URL of the vmselect Prometheus querying
// API for the given tenant, as reachable from the containers attached to
// [Cluster.Network], in the form
// "http://vmselect:8481/select/<tenant>/prometheus". Use it e.g. as the
// "-datasource.url" flag of vmalert. See [Cluster.SelectURL] for the forms of
// tenant.
//
// The "vmselect" alias is shared by all the vmselect nodes, like the
// "vminsert" alias of [Cluster.InternalInsertURL].
func (c *Cluster) InternalSelectURL(tenant string) string {
	return "http://" + vmselectAlias + ":" + vmselectPort + "/select" + vmnode.TenantPath(tenant)
}

// ForceFlush makes the samples that the vmstorage nodes have received so far
// available for querying, by sending a POST request to the
// "/internal/force_flush" endpoint of every vmstorage node. Without a flush,
// new samples can take a few seconds to become searchable.
//
// One call is not always enough: vminsert sends the samples to vmstorage in
// the background, about every 200ms, so a flush right after an insert
// request can come too early. Call ForceFlush together with the query in a
// retry loop, e.g. inside [require.EventuallyWithT], until the samples
// appear.
//
// A query can still miss a flushed sample, for two reasons. First,
// "/api/v1/query" and "/api/v1/query_range" hide the samples newer than 30
// seconds (the "-search.latencyOffset" flag of vmselect): pass the
// "latency_offset=1ms" query argument, use [WithLatencyOffset], or read the
// data with "/api/v1/export". Second, a query without a "time" argument and
// an export without "end" use the current time rounded down to the whole
// second, so they miss a sample timestamped later in that second: the retry
// loop gets it one second later.
//
// ForceFlush returns an error for any response other than 200.
//
// [require.EventuallyWithT]: https://pkg.go.dev/github.com/stretchr/testify/require#EventuallyWithT
func (c *Cluster) ForceFlush(ctx context.Context) error {
	nodes := c.nodes.Storages()
	if len(nodes) == 0 {
		return errors.New("force flush: no vmstorage is running")
	}

	return cluster.ForceFlush(ctx, vmstorageHTTPPort, nodes)
}
