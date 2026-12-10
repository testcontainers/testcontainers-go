// Package vtcluster provides a Testcontainers module for the cluster version of
// VictoriaTraces: one or more vtstorage nodes, one or more vtinsert nodes
// (ingestion) and one or more vtselect nodes (querying), all connected through
// a dedicated Docker network. For custom topologies, such as a multi-level
// cluster setup, start the nodes yourself with the vtstorage, vtinsert and
// vtselect packages.
//
// Every node runs the same VictoriaTraces image: a node started with the
// "-storageNode" flag is a vtinsert or a vtselect node, and a node started
// without it is a vtstorage node. All the nodes serve their HTTP API on port
// 10428, which also carries the traffic between the nodes.
//
// Useful paths relative to [Cluster.InsertEndpoint]:
//   - "/insert/opentelemetry/v1/traces": OpenTelemetry traces ingestion, see
//     [Cluster.OTLPTracesURL].
//
// Useful paths relative to [Cluster.SelectEndpoint]:
//   - "/select/jaeger": the Jaeger querying API, e.g.
//     "/select/jaeger/api/services" and "/select/jaeger/api/traces/<trace_id>".
//   - "/select/tempo": the Tempo querying API, e.g. "/select/tempo/api/search".
//   - "/select/logsql/query": LogsQL querying, where every span is a log
//     entry, e.g. "trace_id:=<trace_id>".
//   - "/select/vmui/": the built-in web UI.
//
// The tenant of a request is selected with the "AccountID" and "ProjectID"
// HTTP headers, for ingestion and for querying alike. Without them, the
// request goes to the tenant 0:0.
//
// Freshly ingested spans are not searchable straight away: see
// [Cluster.ForceFlush], [WithLatencyOffset] and [WithIndexFlushInterval].
package vtcluster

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
	// port is the HTTP port number of every node, used for ingestion, for
	// querying and for the traffic between the nodes.
	port = "10428"
	// httpPort is the HTTP port of every node.
	httpPort = port + "/tcp"

	// vtstorageAliasPrefix is the prefix of the network aliases of the vtstorage
	// nodes: vtstorage-0, vtstorage-1, ...
	vtstorageAliasPrefix = "vtstorage-"
	// vtinsertAlias is the network alias shared by all the vtinsert nodes,
	// which also have their own aliases: vtinsert-0, vtinsert-1, ...
	vtinsertAlias = "vtinsert"
	// vtselectAlias is the network alias shared by all the vtselect nodes,
	// which also have their own aliases: vtselect-0, vtselect-1, ...
	vtselectAlias = "vtselect"

	// otlpTracesPath is the path of the OTLP/HTTP traces ingestion endpoint.
	otlpTracesPath = "/insert/opentelemetry/v1/traces"
)

// Cluster represents a running VictoriaTraces cluster: one or more vtstorage
// containers, one or more vtinsert containers and one or more vtselect
// containers, connected through a dedicated Docker network. Create it with
// [Run]: the zero value is not usable.
//
// A Cluster is not a [testcontainers.Container]: remove it with
// [Cluster.Terminate], not with [testcontainers.CleanupContainer].
type Cluster struct {
	nodes *cluster.Cluster
}

// Run creates a VictoriaTraces cluster from the given image, e.g.
// "victoriametrics/victoria-traces:v0.13.0", which every node runs. To run the
// nodes of a role with another image, pass [testcontainers.WithImage] in the
// customizers of that role.
//
// Run creates a Docker network and starts the vtstorage nodes on it, and then
// the vtinsert nodes and the vtselect nodes: the two roles concurrently, the
// nodes of each role one at a time. The network aliases of the nodes are
// "vtstorage-0", "vtstorage-1", ..., "vtinsert-0", "vtinsert-1", ... and
// "vtselect-0", "vtselect-1", ...; the vtinsert nodes also share the alias
// "vtinsert", and the vtselect nodes the alias "vtselect". Every vtinsert and
// vtselect node gets a "-storageNode" flag that lists all the vtstorage nodes.
// vtinsert also gets "-select.disable" and vtselect "-insert.disable", so each
// of them serves only its own role.
//
// Every node is ready when its "/health" endpoint returns 200. vtselect answers
// it before it can reach the vtstorage nodes, so Run also waits until every
// vtselect node answers a LogsQL query: the query fails with 502 while a
// vtstorage node is unreachable, unless partial responses are allowed with the
// "-search.allowPartialResponse" flag. vtinsert has no such check: it contacts
// the vtstorage nodes only when it has spans to send. The cluster can then
// ingest and query spans.
//
// The module sets its flags before it applies the customizers of a role. So a
// flag passed with [testcontainers.WithCmdArgs] in [WithVTStorageCustomizers],
// [WithVTInsertCustomizers] or [WithVTSelectCustomizers] comes after the flags
// of the module: for a scalar flag the last value wins, while the values of
// "-storageNode" add up. [testcontainers.WithCmd] replaces the flags set before
// it, including the "-storageNode" flag of the module. The final request
// must give insert and select nodes at least one storage address and leave
// "-storageNode" unset on storage nodes.
//
// Insert and select customizers can run concurrently. Create a separate
// stateful wait strategy, such as wait.ForLog, for each role.
//
// Run rejects an invalid option of this package, and an empty image, before it
// creates anything. If any later step fails, Run attempts to remove every
// resource it created. If resources remain, Run returns a partial cluster
// alongside the error so the caller can retry [Cluster.Terminate].
// Cluster nodes own their containers and reject [testcontainers.WithReuseByName].
func Run(ctx context.Context, img string, opts ...Option) (*Cluster, error) {
	settings := defaultOptions()
	for _, opt := range opts {
		if err := opt(&settings); err != nil {
			return nil, fmt.Errorf("run vtcluster: %w", err)
		}
	}

	nodes, err := cluster.Run(ctx, clusterSpec(img, &settings))
	var c *Cluster
	if nodes != nil {
		c = &Cluster{nodes: nodes}
	}
	if err != nil {
		return c, fmt.Errorf("run vtcluster: %w", err)
	}
	return c, nil
}

// clusterSpec describes the containers of the cluster.
func clusterSpec(img string, settings *options) cluster.Spec {
	storages := make([]cluster.Component, settings.storageNodes)
	storageNodes := make([]string, settings.storageNodes)
	for i := range settings.storageNodes {
		alias := vtstorageAliasPrefix + strconv.Itoa(i)
		// No scheme: VictoriaTraces prepends it itself.
		storageNodes[i] = alias + ":" + port
		storages[i] = cluster.Component{Alias: alias, Image: img, Customizers: vtstorageCustomizers(settings)}
	}

	return cluster.Spec{
		Storages: storages,
		Inserts: cluster.Frontends(vtinsertAlias, img, settings.insertNodes, func() []testcontainers.ContainerCustomizer {
			return vtinsertCustomizers(storageNodes, settings)
		}),
		Selects: cluster.Frontends(vtselectAlias, img, settings.selectNodes, func() []testcontainers.ContainerCustomizer {
			return vtselectCustomizers(storageNodes, settings)
		}),
	}
}

// vtstorageCustomizers returns the customizers of a vtstorage node. The
// cluster package attaches the node to the cluster network before applying
// them.
func vtstorageCustomizers(settings *options) []testcontainers.ContainerCustomizer {
	customizers := make([]testcontainers.ContainerCustomizer, 0, 3+len(settings.vtstorageDefaults)+len(settings.vtstorageCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	)
	customizers = append(customizers, settings.vtstorageDefaults...)
	customizers = append(customizers, settings.vtstorageCustomizers...)
	return append(customizers, cluster.RejectStorageNodes)
}

// vtinsertCustomizers returns the customizers of a vtinsert node.
func vtinsertCustomizers(storageNodes []string, settings *options) []testcontainers.ContainerCustomizer {
	customizers := make([]testcontainers.ContainerCustomizer, 0, 4+len(settings.vtinsertCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithCmdArgs("-storageNode="+strings.Join(storageNodes, ","), "-select.disable"),
		// vtinsert contacts the vtstorage nodes only when it has spans to
		// send, so there is nothing more to wait for.
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	)

	customizers = append(customizers, settings.vtinsertCustomizers...)
	return append(customizers, cluster.RequireStorageNodes)
}

// vtselectCustomizers returns the customizers of a vtselect node.
func vtselectCustomizers(storageNodes []string, settings *options) []testcontainers.ContainerCustomizer {
	// vtselect reports healthy before it can reach the vtstorage nodes, while
	// its queries fail with 502 until all of them are reachable.
	probe := vmnode.LogsQLProbeWait(httpPort)

	customizers := make([]testcontainers.ContainerCustomizer, 0,
		4+len(settings.vtselectDefaults)+len(settings.vtselectCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithCmdArgs("-storageNode="+strings.Join(storageNodes, ","), "-insert.disable"),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort), probe),
	)
	customizers = append(customizers, settings.vtselectDefaults...)
	customizers = append(customizers, settings.vtselectCustomizers...)

	return append(customizers, cluster.RequireStorageNodes)
}

// Terminate stops and removes the vtselect, vtinsert and vtstorage containers,
// in this order, and then removes the network of the cluster. It is safe to
// call Terminate on a nil cluster or more than once.
//
// A terminated cluster has no container and no network: the methods that return
// them give nil or an empty slice, and [Cluster.InsertEndpoint],
// [Cluster.OTLPTracesURL], [Cluster.SelectEndpoint] and [Cluster.ForceFlush]
// return an error.
func (c *Cluster) Terminate(ctx context.Context, opts ...testcontainers.TerminateOption) error {
	if c == nil {
		return nil
	}

	return c.nodes.Terminate(ctx, opts...)
}

// VTStorages returns the vtstorage containers, in the order of their network
// aliases ("vtstorage-0", "vtstorage-1", ...). Each one serves the
// VictoriaTraces HTTP API on port 10428, so it can be queried directly: it
// then returns only the spans it stores.
func (c *Cluster) VTStorages() []testcontainers.Container {
	return cluster.Containers(c.nodes.Storages())
}

// VTInsert returns the first vtinsert container ("vtinsert-0"), the one that
// [Cluster.InsertEndpoint] and [Cluster.OTLPTracesURL] point to. See
// [Cluster.VTInserts] for all of them.
func (c *Cluster) VTInsert() testcontainers.Container {
	return c.nodes.Insert()
}

// VTInserts returns the vtinsert containers, in the order of their network
// aliases ("vtinsert-0", "vtinsert-1", ...). See [WithInsertNodes].
func (c *Cluster) VTInserts() []testcontainers.Container {
	return cluster.Containers(c.nodes.Inserts())
}

// VTSelect returns the first vtselect container ("vtselect-0"), the one that
// [Cluster.SelectEndpoint] points to. See [Cluster.VTSelects] for all of
// them.
func (c *Cluster) VTSelect() testcontainers.Container {
	return c.nodes.Select()
}

// VTSelects returns the vtselect containers, in the order of their network
// aliases ("vtselect-0", "vtselect-1", ...). See [WithSelectNodes].
func (c *Cluster) VTSelects() []testcontainers.Container {
	return cluster.Containers(c.nodes.Selects())
}

// Network returns the Docker network the cluster containers are attached to.
// Attach other containers to it (e.g. with [network.WithNetwork]) to reach
// the cluster through [Cluster.InternalInsertEndpoint] and
// [Cluster.InternalSelectEndpoint].
//
// [network.WithNetwork]: https://pkg.go.dev/github.com/testcontainers/testcontainers-go/network#WithNetwork
func (c *Cluster) Network() *testcontainers.DockerNetwork {
	return c.nodes.Network()
}

// InsertEndpoint returns the base URL of the HTTP API of the first vtinsert
// node (see [Cluster.VTInsert]), as reachable from the host, in the form
// "http://host:port". Append the path of an ingestion API to it, e.g.
// "/insert/opentelemetry/v1/traces" (see [Cluster.OTLPTracesURL]).
func (c *Cluster) InsertEndpoint(ctx context.Context) (string, error) {
	endpoint, err := endpoint(ctx, c.nodes.Insert(), vtinsertAlias)
	if err != nil {
		return "", fmt.Errorf("insert endpoint: %w", err)
	}

	return endpoint, nil
}

// OTLPTracesURL returns the URL of the OpenTelemetry (OTLP/HTTP) traces
// ingestion endpoint of the first vtinsert node, as reachable from the host,
// in the form "http://host:port/insert/opentelemetry/v1/traces". The endpoint
// accepts protobuf ("Content-Type: application/x-protobuf") and JSON
// ("Content-Type: application/json") request bodies.
//
// The URL can be passed as is to an OpenTelemetry exporter that takes the
// full URL of the traces endpoint, e.g. with otlptracehttp.WithEndpointURL.
// An exporter that appends "/v1/traces" to a base URL itself, such as one
// configured with OTEL_EXPORTER_OTLP_ENDPOINT, needs the URL without that
// suffix.
func (c *Cluster) OTLPTracesURL(ctx context.Context) (string, error) {
	endpoint, err := c.InsertEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("otlp traces url: %w", err)
	}

	return endpoint + otlpTracesPath, nil
}

// SelectEndpoint returns the base URL of the HTTP API of the first vtselect
// node (see [Cluster.VTSelect]), as reachable from the host, in the form
// "http://host:port". Append the path of a querying API to it, e.g.
// "/select/jaeger/api/traces/<trace_id>".
func (c *Cluster) SelectEndpoint(ctx context.Context) (string, error) {
	endpoint, err := endpoint(ctx, c.nodes.Select(), vtselectAlias)
	if err != nil {
		return "", fmt.Errorf("select endpoint: %w", err)
	}

	return endpoint, nil
}

// endpoint returns the "http://host:port" URL of the HTTP port of ctr, the
// container of the first node with the given shared alias, or an error if
// the cluster has no such node any more.
func endpoint(ctx context.Context, ctr testcontainers.Container, alias string) (string, error) {
	if ctr == nil {
		return "", fmt.Errorf("%s is not running", alias)
	}

	return ctr.PortEndpoint(ctx, httpPort, "http")
}

// InternalInsertEndpoint returns the base URL of the vtinsert HTTP API, as
// reachable from the containers attached to [Cluster.Network]:
// "http://vtinsert:10428". For example, vtagent sends spans to
// "http://vtinsert:10428/insert/opentelemetry/v1/traces".
//
// The "vtinsert" alias is shared by all the vtinsert nodes: Docker resolves
// it to all of them, so clients that resolve it per connection spread their
// requests across the nodes.
func (c *Cluster) InternalInsertEndpoint() string {
	return "http://" + vtinsertAlias + ":" + port
}

// InternalSelectEndpoint returns the base URL of the vtselect HTTP API, as
// reachable from the containers attached to [Cluster.Network]:
// "http://vtselect:10428". With "/select/jaeger" or "/select/tempo" appended,
// it is, for example, the URL of the Jaeger or Tempo datasource of a Grafana
// container attached to that network.
//
// The "vtselect" alias is shared by all the vtselect nodes, like the
// "vtinsert" alias of [Cluster.InternalInsertEndpoint].
func (c *Cluster) InternalSelectEndpoint() string {
	return "http://" + vtselectAlias + ":" + port
}

// ForceFlush sends a POST request to the "/internal/force_flush" endpoint of
// every vtinsert node: each one sends the spans it buffers to the vtstorage
// nodes and then makes every vtstorage node flush its in-memory data, which
// makes the spans searchable. Without it, the spans become searchable about
// two seconds after they are ingested.
//
// One call is not always enough. vtinsert also sends its buffer by itself
// about once a second, and the spans that are on their way to a vtstorage
// node when ForceFlush is called can reach it after the flush. So call
// ForceFlush and the query together in a retry loop (e.g. inside
// [require.EventuallyWithT]) until the spans appear.
//
// A flush does not shorten two other delays. The Jaeger and Tempo searches
// and the LogsQL queries hide the spans whose timestamps are within the last
// "-search.latencyOffset" (30s by default, see [WithLatencyOffset]). And a
// trace can be looked up by its ID only once it is in the trace ID index,
// where the vtstorage nodes write it after up to "-insert.indexFlushInterval"
// (20s by default, see [WithIndexFlushInterval]).
//
// If a flush takes buffered spans and every storage node is down, the insert
// node retries delivery and the call can block. If the background sender
// already took that batch, the call can return 200 while delivery is still
// pending. Use a context with a deadline and check for the spans by querying.
// Each insert node logs failures to flush individual storage nodes. ForceFlush
// returns an error for any response other than 200.
//
// [require.EventuallyWithT]: https://pkg.go.dev/github.com/stretchr/testify/require#EventuallyWithT
func (c *Cluster) ForceFlush(ctx context.Context) error {
	nodes := c.nodes.Inserts()
	if len(nodes) == 0 {
		return errors.New("force flush: vtinsert is not running")
	}

	// Every vtinsert node buffers the spans it receives, so flush all of them.
	return cluster.ForceFlush(ctx, httpPort, nodes)
}
