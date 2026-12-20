// Package vlcluster provides a Testcontainers module for the cluster version of
// VictoriaLogs: one or more vlstorage nodes, one or more vlinsert nodes
// (ingestion) and one or more vlselect nodes (querying), all connected through
// a dedicated Docker network. For custom topologies, such as a multi-level
// cluster setup, start the nodes yourself with the vlstorage, vlinsert and
// vlselect packages.
//
// Every node runs the same VictoriaLogs image: a node started with the
// "-storageNode" flag is a vlinsert or a vlselect node, and a node started
// without it is a vlstorage node. All the nodes serve their HTTP API on port
// 9428, which also carries the traffic between the nodes.
//
// Useful paths relative to [Cluster.InsertEndpoint]:
//   - "/insert/jsonline": JSON lines ingestion, see [Cluster.JSONLineURL].
//   - "/insert/elasticsearch/_bulk": Elasticsearch bulk API ingestion.
//   - "/insert/loki/api/v1/push": Loki push API ingestion.
//   - "/insert/opentelemetry/v1/logs": OpenTelemetry logs ingestion, in the
//     protobuf encoding only.
//   - "/insert/native": the native protocol, used by vlagent.
//
// Useful paths relative to [Cluster.SelectEndpoint]:
//   - "/select/logsql/query": LogsQL querying.
//   - "/select/vmui/": the built-in web UI.
//
// The tenant of a request is selected with the "AccountID" and "ProjectID"
// HTTP headers, for ingestion and for querying alike. Without them, the
// request goes to the tenant 0:0.
//
// Freshly ingested logs are not searchable straight away: see
// [Cluster.ForceFlush].
package vlcluster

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
	port = "9428"
	// httpPort is the HTTP port of every node.
	httpPort = port + "/tcp"

	// vlstorageAliasPrefix is the prefix of the network aliases of the vlstorage
	// nodes: vlstorage-0, vlstorage-1, ...
	vlstorageAliasPrefix = "vlstorage-"
	// vlinsertAlias is the network alias shared by all the vlinsert nodes,
	// which also have their own aliases: vlinsert-0, vlinsert-1, ...
	vlinsertAlias = "vlinsert"
	// vlselectAlias is the network alias shared by all the vlselect nodes,
	// which also have their own aliases: vlselect-0, vlselect-1, ...
	vlselectAlias = "vlselect"
)

// Cluster represents a running VictoriaLogs cluster: one or more vlstorage
// containers, one or more vlinsert containers and one or more vlselect
// containers, connected through a dedicated Docker network. Create it with
// [Run]: the zero value is not usable.
//
// A Cluster is not a [testcontainers.Container]: remove it with
// [Cluster.Terminate], not with [testcontainers.CleanupContainer].
type Cluster struct {
	nodes *cluster.Cluster
}

// Run creates a VictoriaLogs cluster from the given image, e.g.
// "victoriametrics/victoria-logs:v1.55.0", which every node runs. To run the
// nodes of a role with another image, pass [testcontainers.WithImage] in the
// customizers of that role.
//
// Run creates a Docker network and starts the vlstorage nodes on it, and then
// the vlinsert nodes and the vlselect nodes: the two roles concurrently, the
// nodes of each role one at a time. The network aliases of the nodes are
// "vlstorage-0", "vlstorage-1", ..., "vlinsert-0", "vlinsert-1", ... and
// "vlselect-0", "vlselect-1", ...; the vlinsert nodes also share the alias
// "vlinsert", and the vlselect nodes the alias "vlselect". Every vlinsert and
// vlselect node gets a "-storageNode" flag that lists all the vlstorage nodes.
// vlinsert also gets "-select.disable" and vlselect "-insert.disable", so each
// of them serves only its own role.
//
// Every node is ready when its "/health" endpoint returns 200. vlselect answers
// it before it can reach the vlstorage nodes, so Run also waits until every
// vlselect node answers a LogsQL query: the query fails with 502 while a
// vlstorage node is unreachable, unless partial responses are allowed with the
// "-search.allowPartialResponse" flag. vlinsert has no such check: it contacts
// the vlstorage nodes only when it has logs to send. The cluster can then
// ingest and query logs.
//
// The module sets its flags before it applies the customizers of a role. So a
// flag passed with [testcontainers.WithCmdArgs] in [WithVLStorageCustomizers],
// [WithVLInsertCustomizers] or [WithVLSelectCustomizers] comes after the flags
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
			return nil, fmt.Errorf("run vlcluster: %w", err)
		}
	}

	nodes, err := cluster.Run(ctx, clusterSpec(img, &settings))
	var c *Cluster
	if nodes != nil {
		c = &Cluster{nodes: nodes}
	}
	if err != nil {
		return c, fmt.Errorf("run vlcluster: %w", err)
	}
	return c, nil
}

// clusterSpec describes the containers of the cluster.
func clusterSpec(img string, settings *options) cluster.Spec {
	storages := make([]cluster.Component, settings.storageNodes)
	storageNodes := make([]string, settings.storageNodes)
	for i := range settings.storageNodes {
		alias := vlstorageAliasPrefix + strconv.Itoa(i)
		// No scheme: VictoriaLogs prepends it itself.
		storageNodes[i] = alias + ":" + port
		storages[i] = cluster.Component{Alias: alias, Image: img, Customizers: vlstorageCustomizers(settings)}
	}

	return cluster.Spec{
		Storages: storages,
		Inserts: cluster.Frontends(vlinsertAlias, img, settings.insertNodes, func() []testcontainers.ContainerCustomizer {
			return vlinsertCustomizers(storageNodes, settings)
		}),
		Selects: cluster.Frontends(vlselectAlias, img, settings.selectNodes, func() []testcontainers.ContainerCustomizer {
			return vlselectCustomizers(storageNodes, settings)
		}),
	}
}

// vlstorageCustomizers returns the customizers of a vlstorage node. The
// cluster package attaches the node to the cluster network before applying
// them.
func vlstorageCustomizers(settings *options) []testcontainers.ContainerCustomizer {
	customizers := make([]testcontainers.ContainerCustomizer, 0, 3+len(settings.vlstorageDefaults)+len(settings.vlstorageCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	)
	customizers = append(customizers, settings.vlstorageDefaults...)
	customizers = append(customizers, settings.vlstorageCustomizers...)
	return append(customizers, cluster.RejectStorageNodes)
}

// vlinsertCustomizers returns the customizers of a vlinsert node.
func vlinsertCustomizers(storageNodes []string, settings *options) []testcontainers.ContainerCustomizer {
	customizers := make([]testcontainers.ContainerCustomizer, 0, 4+len(settings.vlinsertCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithCmdArgs("-storageNode="+strings.Join(storageNodes, ","), "-select.disable"),
		// vlinsert contacts the vlstorage nodes only when it has logs to
		// send, so there is nothing more to wait for.
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	)

	customizers = append(customizers, settings.vlinsertCustomizers...)
	return append(customizers, cluster.RequireStorageNodes)
}

// vlselectCustomizers returns the customizers of a vlselect node.
func vlselectCustomizers(storageNodes []string, settings *options) []testcontainers.ContainerCustomizer {
	// vlselect reports healthy before it can reach the vlstorage nodes, while
	// its queries fail with 502 until all of them are reachable.
	probe := vmnode.LogsQLProbeWait(httpPort)

	customizers := make([]testcontainers.ContainerCustomizer, 0,
		4+len(settings.vlselectDefaults)+len(settings.vlselectCustomizers))
	customizers = append(customizers,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithCmdArgs("-storageNode="+strings.Join(storageNodes, ","), "-insert.disable"),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort), probe),
	)
	customizers = append(customizers, settings.vlselectDefaults...)
	customizers = append(customizers, settings.vlselectCustomizers...)

	return append(customizers, cluster.RequireStorageNodes)
}

// Terminate stops and removes the vlselect, vlinsert and vlstorage containers,
// in this order, and then removes the network of the cluster. It is safe to
// call Terminate on a nil cluster or more than once.
//
// A terminated cluster has no container and no network: the methods that return
// them give nil or an empty slice, and [Cluster.InsertEndpoint],
// [Cluster.JSONLineURL], [Cluster.SelectEndpoint] and [Cluster.ForceFlush]
// return an error.
func (c *Cluster) Terminate(ctx context.Context, opts ...testcontainers.TerminateOption) error {
	if c == nil {
		return nil
	}

	return c.nodes.Terminate(ctx, opts...)
}

// VLStorages returns the vlstorage containers, in the order of their network
// aliases ("vlstorage-0", "vlstorage-1", ...). Each one serves the
// VictoriaLogs HTTP API on port 9428, so it can be queried directly: it then
// returns only the logs it stores.
func (c *Cluster) VLStorages() []testcontainers.Container {
	return cluster.Containers(c.nodes.Storages())
}

// VLInsert returns the first vlinsert container ("vlinsert-0"), the one that
// [Cluster.InsertEndpoint] and [Cluster.JSONLineURL] point to. See
// [Cluster.VLInserts] for all of them.
func (c *Cluster) VLInsert() testcontainers.Container {
	return c.nodes.Insert()
}

// VLInserts returns the vlinsert containers, in the order of their network
// aliases ("vlinsert-0", "vlinsert-1", ...). See [WithInsertNodes].
func (c *Cluster) VLInserts() []testcontainers.Container {
	return cluster.Containers(c.nodes.Inserts())
}

// VLSelect returns the first vlselect container ("vlselect-0"), the one that
// [Cluster.SelectEndpoint] points to. See [Cluster.VLSelects] for all of
// them.
func (c *Cluster) VLSelect() testcontainers.Container {
	return c.nodes.Select()
}

// VLSelects returns the vlselect containers, in the order of their network
// aliases ("vlselect-0", "vlselect-1", ...). See [WithSelectNodes].
func (c *Cluster) VLSelects() []testcontainers.Container {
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

// InsertEndpoint returns the base URL of the HTTP API of the first vlinsert
// node (see [Cluster.VLInsert]), as reachable from the host, in the form
// "http://host:port". Append the path of an ingestion API to it, e.g.
// "/insert/jsonline" (see [Cluster.JSONLineURL]), "/insert/elasticsearch/_bulk"
// or "/insert/loki/api/v1/push".
func (c *Cluster) InsertEndpoint(ctx context.Context) (string, error) {
	endpoint, err := endpoint(ctx, c.nodes.Insert(), vlinsertAlias)
	if err != nil {
		return "", fmt.Errorf("insert endpoint: %w", err)
	}

	return endpoint, nil
}

// JSONLineURL returns the URL of the JSON lines ingestion endpoint of the
// first vlinsert node, as reachable from the host, in the form
// "http://host:port/insert/jsonline". The request body holds one JSON object
// per line; the "_msg_field", "_time_field" and "_stream_fields" query
// arguments select the message, timestamp and log stream fields.
//
// Do not send the body with the "application/x-www-form-urlencoded" or
// "multipart/form-data" content type, which some HTTP clients use by default:
// VictoriaLogs then parses the body as a form and stores nothing, while still
// responding with 200. Use e.g. "application/stream+json".
func (c *Cluster) JSONLineURL(ctx context.Context) (string, error) {
	endpoint, err := c.InsertEndpoint(ctx)
	if err != nil {
		return "", fmt.Errorf("json line url: %w", err)
	}

	return endpoint + "/insert/jsonline", nil
}

// SelectEndpoint returns the base URL of the HTTP API of the first vlselect
// node (see [Cluster.VLSelect]), as reachable from the host, in the form
// "http://host:port". Append the path of a querying API to it, e.g.
// "/select/logsql/query".
func (c *Cluster) SelectEndpoint(ctx context.Context) (string, error) {
	endpoint, err := endpoint(ctx, c.nodes.Select(), vlselectAlias)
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

// InternalInsertEndpoint returns the base URL of the vlinsert HTTP API, as
// reachable from the containers attached to [Cluster.Network]:
// "http://vlinsert:9428". For example, vlagent sends logs to
// "http://vlinsert:9428/insert/native".
//
// The "vlinsert" alias is shared by all the vlinsert nodes: Docker resolves
// it to all of them, so clients that resolve it per connection spread their
// requests across the nodes.
func (c *Cluster) InternalInsertEndpoint() string {
	return "http://" + vlinsertAlias + ":" + port
}

// InternalSelectEndpoint returns the base URL of the vlselect HTTP API, as
// reachable from the containers attached to [Cluster.Network]:
// "http://vlselect:9428". It is, for example, the URL of the VictoriaLogs
// datasource of a Grafana container attached to that network.
//
// The "vlselect" alias is shared by all the vlselect nodes, like the
// "vlinsert" alias of [Cluster.InternalInsertEndpoint].
func (c *Cluster) InternalSelectEndpoint() string {
	return "http://" + vlselectAlias + ":" + port
}

// ForceFlush sends a POST request to the "/internal/force_flush" endpoint of
// every vlinsert node: each one sends the logs it buffers to the vlstorage
// nodes and then makes every vlstorage node flush its in-memory data, which
// makes the logs searchable. Without it, the logs become searchable about
// two seconds after they are ingested.
//
// One call is not always enough. vlinsert also sends its buffer by itself
// about once a second, and the logs that are on their way to a vlstorage node
// when ForceFlush is called can reach it after the flush. So call ForceFlush
// and the query together in a retry loop (e.g. inside
// [require.EventuallyWithT]) until the logs appear.
//
// If a flush takes buffered logs and every storage node is down, the insert
// node retries delivery and the call can block. If the background sender
// already took that batch, the call can return 200 while delivery is still
// pending. Use a context with a deadline and check for the logs by querying.
// Each insert node logs failures to flush individual storage nodes. ForceFlush
// returns an error for any response other than 200.
//
// [require.EventuallyWithT]: https://pkg.go.dev/github.com/stretchr/testify/require#EventuallyWithT
func (c *Cluster) ForceFlush(ctx context.Context) error {
	nodes := c.nodes.Inserts()
	if len(nodes) == 0 {
		return errors.New("force flush: vlinsert is not running")
	}

	// Every vlinsert node buffers the logs it receives, so flush all of them.
	return cluster.ForceFlush(ctx, httpPort, nodes)
}
