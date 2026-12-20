# VictoriaStack

Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

## Introduction

The [VictoriaStack](https://docs.victoriametrics.com/victoriastack/) module runs [VictoriaMetrics](https://docs.victoriametrics.com/victoriametrics/) for metrics, [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/) for logs, and [VictoriaTraces](https://docs.victoriametrics.com/victoriatraces/) for traces. All three can use [vmauth](#vmauth) for access control, [vmalert](#vmalert) for alerting and recording rules, and [vmanomaly](#vmanomaly) for anomaly detection. The module also provides [Prometheus Alertmanager](#alertmanager) for alert notifications.

Every component has its own package, with a `Run` function that starts it, e.g. `github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle`:

| Section | Package | Starts | Container HTTP port |
|---|---|---|---|
| [VMSingle](#vmsingle) | `vmsingle` | single-node VictoriaMetrics | `8428` |
| [VMCluster](#vmcluster) | `vmcluster` | a VictoriaMetrics cluster | vmstorage `8482`, vminsert `8480`, vmselect `8481` |
| [VMStorage](#vmstorage) | `vmstorage` | a standalone vmstorage node | `8482` |
| [VMInsert](#vminsert) | `vminsert` | a standalone vminsert node | `8480` |
| [VMSelect](#vmselect) | `vmselect` | a standalone vmselect node | `8481` |
| [VMAgent](#vmagent) | `vmagent` | vmagent, which scrapes and receives metrics and forwards them with remote write | `8429` |
| [VMAlert](#vmalert) | `vmalert` | vmalert, which evaluates alerting and recording rules | `8880` |
| [Alertmanager](#alertmanager) | `alertmanager` | the Prometheus Alertmanager, which receives the alerts of vmalert | `9093` |
| [VMAuth](#vmauth) | `vmauth` | vmauth, the authenticating proxy and load balancer | `8427` |
| [VMEstimator](#vmestimator) | `vmestimator` | vmestimator, the real-time cardinality estimator | `8490` |
| [VMAnomaly](#vmanomaly) | `vmanomaly` | vmanomaly, the enterprise anomaly detection service | `8490` |
| [VLSingle](#vlsingle) | `vlsingle` | single-node VictoriaLogs | `9428` |
| [VLCluster](#vlcluster) | `vlcluster` | a VictoriaLogs cluster | `9428` on each vlstorage, vlinsert and vlselect node |
| [VLStorage](#vlstorage) | `vlstorage` | a standalone vlstorage node | `9428` |
| [VLInsert](#vlinsert) | `vlinsert` | a standalone vlinsert node | `9428` |
| [VLSelect](#vlselect) | `vlselect` | a standalone vlselect node | `9428` |
| [VLAgent](#vlagent) | `vlagent` | vlagent, which receives logs and forwards them to VictoriaLogs | `9429` |
| [VTSingle](#vtsingle) | `vtsingle` | single-node VictoriaTraces | `10428` |
| [VTCluster](#vtcluster) | `vtcluster` | a VictoriaTraces cluster | `10428` on each vtstorage, vtinsert and vtselect node |
| [VTStorage](#vtstorage) | `vtstorage` | a standalone vtstorage node | `10428` |
| [VTInsert](#vtinsert) | `vtinsert` | a standalone vtinsert node | `10428` |
| [VTSelect](#vtselect) | `vtselect` | a standalone vtselect node | `10428` |
| [VTAgent](#vtagent) | `vtagent` | vtagent, which receives OpenTelemetry traces and forwards them to VictoriaTraces | `10429` |

The module uses each component’s application defaults. Use its options to set individual parameters, or pass flags with `testcontainers.WithCmdArgs`.

### Tested images

- `victoriametrics/victoria-metrics`, `vmagent`, `vmalert` and `vmauth` with the tag `v1.158.0`, and the cluster images `victoriametrics/vmstorage`, `vminsert` and `vmselect` with the tag `v1.158.0-cluster`;
- `victoriametrics/victoria-logs` and `vlagent` with the tag `v1.55.0`;
- `victoriametrics/victoria-traces` and `vtagent` with the tag `v0.13.0`;
- `victoriametrics/vmestimator:v0.1.19`, `victoriametrics/vmanomaly:v1.33.2` and `prom/alertmanager:v0.35.1`.

The storage, insert and select nodes of VictoriaLogs and VictoriaTraces run the single-node image. The VictoriaLogs and VictoriaTraces images, including vlagent and vtagent, have no shell: check these containers with HTTP requests, not with `Exec`.

## Adding this module to your project dependencies

Please run the following command to add the VictoriaStack module to your Go dependencies:

```
go get github.com/testcontainers/testcontainers-go/modules/victoriastack
```

## Usage example

Start a single-node VictoriaMetrics server that keeps the data for one day:

<!--codeinclude-->
[Run a VMSingle container](../../modules/victoriastack/vmsingle/examples_test.go) inside_block:runVMSingleContainer
<!--/codeinclude-->

## Common behavior

### Starting a component

Each standalone package exposes the following `Run` function.

```go
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error)
```

Pass the context, Docker image and any package-specific or [common Testcontainers options](#common-testcontainers-options). Each package returns its own `*Container` type. The [cluster packages](#clusters) return a `*Cluster`.

### Container command

Every image runs the component itself as its entrypoint, so the container command is a list of command-line flags, in the `-flag=value` form (Alertmanager and vmanomaly differ, see their sections).

Use `testcontainers.WithCmdArgs` to append flags to the module's command. For example, pass `vmestimator.WithConfig(r)` and `testcontainers.WithCmdArgs("-cardinalityMetrics.cacheTTL=0")` to use the copied config and disable caching of cardinality estimates.

`testcontainers.WithCmd` replaces the current command. VMAuth, VMEstimator and VMAnomaly add the config path before applying command options, so `WithCmd` can remove that path even when the config option appears later in the call to `Run`.

For VictoriaMetrics flags, the last scalar value wins. For example, `testcontainers.WithCmdArgs("-retentionPeriod=2d")` overrides an earlier `WithRetentionPeriod("1d")`. Array flags such as vmagent's `-remoteWrite.url` accumulate values. When checking `-storageNode` or `-remoteWrite.url`, cluster nodes and agents also read flags passed after the executable in `testcontainers.WithEntrypoint`.

For flags parsed by VictoriaMetrics, VictoriaLogs and VictoriaTraces, the module resolves `%{VAR}` placeholders before checking the command, including nested references in request environment values. For example, `-dryRun=%{CHECK_ONLY}` with `testcontainers.WithEnv(map[string]string{"CHECK_ONLY": "%{MODE}", "MODE": "true"})` selects the dry-run wait. This expansion also applies when `-envflag.enable` is off. With `-envflag.enable`, an unset command-line flag can take its value from the environment, with dots in its name replaced by underscores and the optional command-line `-envflag.prefix` prepended.

For values starting with a dash, use `-name=-value`. The module's startup checks treat a separate argument starting with a dash as a flag.

Cluster packages supply the flags that connect their nodes. Options that copy configuration files also supply the paths the component needs to read them.

### Startup and errors

`Run` waits for the readiness check documented for each component. Several components serve `/health` before they can handle data, so the module also checks an endpoint that exercises the operation, such as a query on a select node. The default wait has a 60-second deadline unless the component section specifies another.

Each package documents the checks it makes before container creation. For example, in server mode `vmagent.Run` rejects a missing remote write URL before creating the container. If the URL has an unsupported scheme, vmagent exits at startup and `Run` returns the container with an error. When a default health check fails because the container has exited, the error includes its last log line. Call `testcontainers.CleanupContainer(t, ctr)` before checking the error.

File-based configuration options check that the host path points to a regular file before creating the container. Reader-based configuration options read the contents on first use and supply an independent copy to each container.

### Dry runs

VMSingle, VMAgent, VMAlert and VMAuth can check their configuration and exit. `WithDryRun()` adds `-dryRun` to the command. The default wait reads the arguments Docker passed to the executable, including flags in an exec-form `ENTRYPOINT`. Docker appends `CMD` after the entrypoint arguments, so `testcontainers.WithCmdArgs("-dryRun=false")` overrides an entrypoint’s `-dryRun`. If the command omits `-dryRun`, setting `-envflag.enable` lets the component read `dryRun` from its environment.

VMSingle and VMAgent also exit when `-promscrape.config.dryRun` is enabled. VMAgent checks only its scrape configuration in that mode and needs no remote write URL. VMAnomaly supports [WithDryRun](#vmanomaly-withdryrun) to validate its configuration without accepting the ESA.

VMAgent, VMAlert and VMAnomaly check required options before creating a container. If a custom image sets dry-run mode in its own `ENTRYPOINT`, pass `WithDryRun()` to `Run` as well so those checks see the mode.

In dry-run mode, `Run` waits for the container to exit and reports the last log line if the check fails. For a dry run or replay using an exit wait, `ctr.IsRunning()` checks Docker for up to five seconds and returns true only if Docker reports the process running. Use `ctr.State(ctx)` to supply a deadline and receive inspection errors. An explicit `testcontainers.WithWaitStrategy` replaces this default. Its strategy must handle a process that exits without serving HTTP and must check the exit code if validation success matters. Use `testcontainers.WithAdditionalWaitStrategy` to keep the default exit-code check and add another condition.

### Wiring components together

The components work together on a Docker network. Create one with `network.New`, attach the containers to it with `network.WithNetwork`, and give each one a network alias. A URL that a component connects to, e.g. a remote write URL passed to an option, is resolved inside its container, so it uses a network alias and the container port of the [table above](#introduction), e.g. `http://vmsingle:8428`. The URL methods of the module, such as `HTTPEndpoint`, return URLs mapped to the host, for the test process. Only the `Internal...` methods of the clusters return network-alias URLs.

The examples use the package name as the network alias of a container, e.g. `vmsingle` or `vmalert`, and `vmstorage-0` for a storage node.

The cluster packages create their own network, see [Clusters](#clusters). The packages of the standalone cluster nodes do not, see [Standalone cluster nodes](#standalone-cluster-nodes).

### Clusters

Each cluster package starts storage, insert and select nodes on a shared network. Pass options from the same package as `Run`. [VMCluster](#vmcluster) takes a separate image for each role.

```go
func Run(ctx context.Context, vmstorageImg, vminsertImg, vmselectImg string, opts ...Option) (*Cluster, error)
```

[VLCluster](#vlcluster) and [VTCluster](#vtcluster) use one image for all three roles.

```go
func Run(ctx context.Context, img string, opts ...Option) (*Cluster, error)
```

`Run` creates a Docker network and starts the storage nodes on it one at a time. Then it starts the insert nodes and the select nodes: the two roles concurrently, the nodes of each role one at a time. Every insert and select node gets a `-storageNode` flag that lists all the storage nodes.

- `WithStorageNodes(n int)`, `WithInsertNodes(n int)` and `WithSelectNodes(n int)` set the number of nodes of each role. Each defaults to `1`, and `n` must be at least `1`.
- The network aliases of the nodes are the name of the role, numbered from 0: e.g. `vmstorage-0`, `vminsert-0`, `vmselect-0`. The insert nodes also share the alias of their role, e.g. `vminsert`, and so do the select nodes. Docker resolves a shared alias to all the nodes of the role, so clients that resolve it per connection spread their requests across them.
- The methods that return a host URL use the first node of the role (`-0`). The `Internal...` methods return the URL of the shared alias, for containers attached to `Network()`: e.g. `vmagent.WithRemoteWriteURL(cluster.InternalInsertURL("0") + "/api/v1/write")` together with `network.WithNetwork([]string{"vmagent"}, cluster.Network())`.
- The customizers of a role, e.g. `WithVMInsertCustomizers`, apply to every node of that role, after the flags of the module. Pass the common Testcontainers options there. Give a file to copy as a `testcontainers.ContainerFile` with a `HostFilePath`, not a `Reader`: the first node reads the `Reader` to the end, and the other nodes get an empty file.
- `testcontainers.WithCmd` in the customizers of a role also removes the flags of the module, including `-storageNode`, and `testcontainers.WithWaitStrategy` replaces the readiness check of the role. The final request for an insert or select node must specify at least one storage address. VictoriaLogs and VictoriaTraces storage nodes must leave `-storageNode` unset to store data locally.

`Run` rejects an invalid option of the package, and an empty image, before it creates anything. An invalid customizer of a role fails only when `Run` starts the first node of that role. Each cluster owns its nodes. Role customizers that enable container reuse, including `testcontainers.WithReuseByName`, return an error before creating or attaching that node. If an insert or select node fails to start, `Run` cancels startup of the other role. On any failure after network creation, it tries to remove all owned resources with a separate one-minute deadline, even when the caller has canceled the startup context. The returned error includes any cleanup errors. If resources remain, `Run` also returns a partial cluster so the caller can retry cleanup. Otherwise the cluster is `nil`.

Cluster log consumers continue receiving logs after the startup context is canceled. During `Terminate` and startup rollback, cleanup waits a bounded time after stopping each node for its log producer to finish delivering shutdown logs. Delivery is best effort. If a consumer blocks in `Accept`, cleanup can return while the callback is still running.

Register cluster cleanup before checking the error from `Run`, for example with `t.Cleanup(func() { require.NoError(t, cluster.Terminate(context.Background())) })`. `Terminate` stops and removes the select, insert and storage nodes in that order, then removes the network. Pass `testcontainers.RemoveVolumes` to remove named volumes after all nodes have released their mounts. If node removal fails, pass the volume names again when retrying `Terminate`. If volume removal fails, retry with the names that still need removal. Calling `Terminate` on a `nil` cluster is safe. Once cleanup succeeds, the container accessors return `nil` or an empty slice, and the host URL methods and `ForceFlush` return an error.

### Standalone cluster nodes

The storage, insert and select packages ([VMStorage](#vmstorage), [VMInsert](#vminsert), [VMSelect](#vmselect), [VLStorage](#vlstorage), [VLInsert](#vlinsert), [VLSelect](#vlselect), [VTStorage](#vtstorage), [VTInsert](#vtinsert) and [VTSelect](#vtselect)) start one node each, and create no network. Use them for topologies that the cluster packages do not build, such as a multi-level cluster setup. For a regular cluster, use the cluster package of the product.

An insert or select node needs at least one storage node. Set it with `WithStorageNodes`, with a `-storageNode` flag passed with `testcontainers.WithCmdArgs`, or with the `storageNode` environment variable when the `-envflag.enable` flag is set. `Run` returns an error, before it creates the container, if no storage node is configured, or if a `-storageNode` item is empty or blank, e.g. from `-storageNode=` or a trailing comma.

`WithStorageNodes(addrs ...string)` adds one `-storageNode` flag per address. An address is `host:port`, as reachable from inside the container, e.g. the network alias of a storage node on the same network. The option rejects an empty or blank address, an address with a URL scheme such as `http://`, and an address that contains a comma, whitespace or a quote. For VictoriaLogs and VictoriaTraces storage nodes that serve HTTPS, also pass the `-storageNode.tls` flag with `testcontainers.WithCmdArgs`.

Start the storage nodes first: `Run` of a select node, and of vminsert, waits until the node can reach its storage nodes.

In a [multi-level cluster setup](https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/#multi-level-cluster-setup), the storage nodes of a top-level insert or select node are lower-level insert or select nodes. For example, each lower-level cluster runs in its own availability zone, and the top-level nodes span all the zones. Put all the nodes on one network, and start the lower-level clusters before the top-level nodes. The insert section of each product describes its setup and has an example.

### Tenants

The VictoriaMetrics cluster ([VMCluster](#vmcluster), [VMInsert](#vminsert), [VMSelect](#vmselect)) takes the tenant from the URL path: `/insert/<tenant>/prometheus` and `/select/<tenant>/prometheus`. The URL methods of these packages take a `tenant` argument, one of:

- `"<accountID>:<projectID>"`, e.g. `"1:2"`, or `"<accountID>"` for the project `0` of the account: `"1"` is `1:0`, and does not see the data of `1:2`.
- `"multitenant"`: for ingestion, the tenant of each sample comes from its `vm_account_id` and `vm_project_id` labels, which are removed from the stored series. For queries, the URL reads all the tenants, and the result series get these two labels.
- `""`: the URL has no tenant, e.g. `/insert/prometheus`, and the tenant comes from the `AccountID` and `ProjectID` request headers. vminsert and vmselect enable [multitenancy via headers](https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/#multitenancy-via-headers) by default.

A missing label or header means `0`. A multitenant query can miss a tenant created after an earlier multitenant query: vmselect caches the list of tenants for 5 minutes (`-search.tenantCacheExpireDuration`).

VictoriaLogs and VictoriaTraces take the tenant from the `AccountID` and `ProjectID` HTTP headers, for ingestion and for queries alike. Without them, a request goes to the tenant `0:0`. So their URL methods take no tenant. In a multi-level cluster setup, the insert nodes send the tenant to the nodes below them with every log entry or span, and the select nodes with every query, so it is kept through all the levels. vlagent and vtagent set the tenant of the data they forward as their sections describe.

### vmalert proxy

Nine packages have a `WithVMAlertProxyURL(rawURL string)` option, which sets the `-vmalert.proxyURL` flag: the component forwards some requests to [vmalert](#vmalert) at this URL.

- [VMSingle](#vmsingle), [VMSelect](#vmselect) and [VMCluster](#vmcluster) forward the alerting API requests, such as `/api/v1/rules` and `/api/v1/alerts` (under `/select/<tenant>/prometheus` on vmselect nodes), e.g. for Grafana alerting.
- [VLSingle](#vlsingle), [VLSelect](#vlselect), [VLCluster](#vlcluster), [VTSingle](#vtsingle), [VTSelect](#vtselect) and [VTCluster](#vtcluster) forward the requests that start with `/select/vmalert/`, e.g. `/select/vmalert/api/v1/rules`.

The URL is resolved inside the container, e.g. `http://vmalert:8880` with the network alias of a vmalert container on the same network; for a cluster, attach vmalert to `Network()`. vmalert can start after the component: the component connects to it only when it forwards a request. Supply an absolute `http` or `https` URL with a host.

### Reading freshly ingested data

The components buffer ingested data before it becomes searchable, so a test that writes data and reads it back at once can miss it. `ForceFlush` makes the data that a node has received searchable. It is a method of VMSingle, VMStorage, VMCluster, VLSingle, VLStorage, VLInsert, VLCluster, VTSingle, VTStorage, VTInsert and VTCluster.

- On a single-node server, and on a VLStorage or VTStorage node for the data sent to it directly, one `ForceFlush` call before the query is enough.
- Data sent through an insert node (also the insert nodes of a cluster), an agent, vmalert or vmanomaly reaches the storage in the background, so a flush can come before the data arrives, also when every node is reachable. Call `ForceFlush` and the query together in a retry loop, e.g. inside `require.EventuallyWithT`, until the data appears. A fixed sleep is not a substitute.
- `ForceFlush` sends an empty `POST /internal/force_flush` request and returns an error if the node responds with a status other than `200 OK`.

#### Fresh metrics (VictoriaMetrics)

This applies to [VMSingle](#vmsingle), [VMCluster](#vmcluster) and the standalone [VMStorage](#vmstorage), [VMInsert](#vminsert) and [VMSelect](#vmselect) nodes, and to the data written to them by [VMAgent](#vmagent), [VMAlert](#vmalert) and [VMAnomaly](#vmanomaly).

- **Flush.** New samples can take a few seconds to become searchable. `ForceFlush` sends `POST /internal/force_flush` to VMSingle, VMStorage, or every storage node in a VMCluster. When writing through a standalone vminsert, flush its storage nodes.
- **Latency offset.** `/api/v1/query` and `/api/v1/query_range` hide the samples newer than 30 seconds (`-search.latencyOffset`). To read them, add the `latency_offset=1ms` query argument (`latency_offset=0` is rejected with `400 Bad Request`), start VMSingle, VMSelect or VMCluster with `WithLatencyOffset(0)`, or read the data with `/api/v1/export`, which ignores the offset.
- **Query time.** A query without a `time` argument, and an export without `end`, use the current time rounded down to the whole second. They miss a sample timestamped later in that second, also after a flush and with a zero latency offset. Timestamp the samples of a test a few seconds in the past, or retry the query.
- **Response cache.** A repeated range query can return a cached response that misses the samples backfilled after the first query with historical timestamps (older than 5 minutes). Single-node VictoriaMetrics resets its cache by itself up to about 5 seconds after such samples arrive; vmselect does not. `WithDisableCache` of VMSingle, VMSelect and VMCluster turns the cache off.

##### Instant query helper

The examples use `vmtest.QueryValue` to read the first sample returned by an instant query. To use it in your project, copy this file into a local `vmtest` package and import that package in your test.

<!--codeinclude-->
[query_value.go](../../modules/victoriastack/internal/vmtest/query_value.go)
<!--/codeinclude-->

#### Fresh logs (VictoriaLogs)

This applies to [VLSingle](#vlsingle), [VLCluster](#vlcluster) and the standalone [VLStorage](#vlstorage), [VLInsert](#vlinsert) and [VLSelect](#vlselect) nodes, and to the logs forwarded by [VLAgent](#vlagent).

- **Flush.** `ForceFlush` sends a `POST` request to `/internal/force_flush` (a `GET` gets `405 Method Not Allowed`). On VLInsert and on every vlinsert node of a VLCluster, the node first sends the logs it buffers to its storage nodes, then flushes each of them. vlagent has no flush endpoint: flush the storage behind it. Without a flush, new logs become searchable after about a second on a single node, and after about two seconds through an insert node.
- **Unreachable storage.** If a flush takes a buffered batch and every storage node is down, the insert node retries delivery and the call can block. If the background sender already took the batch, the call can return `200 OK` while delivery is still pending. Use a context with a deadline and check for the logs with a query.

#### Fresh traces (VictoriaTraces)

This applies to [VTSingle](#vtsingle), [VTCluster](#vtcluster) and the standalone [VTStorage](#vtstorage), [VTInsert](#vtinsert) and [VTSelect](#vtselect) nodes, and to the spans forwarded by [VTAgent](#vtagent).

- **Flush.** `ForceFlush` works as for VictoriaLogs, with the same `POST` request, the same flush through the insert nodes, and the same behavior when storage is unreachable. The flush can block on a batch it takes itself or return `200 OK` while the background sender retries delivery. vtagent has no flush endpoint. Without a flush, new spans become searchable after about a second on a single node, and after about two seconds through an insert node.
- **Latency offset.** The Jaeger and Tempo searches and the LogsQL queries hide the spans whose timestamps are within the last 30 seconds (`-search.latencyOffset`). Start VTSingle, VTSelect or VTCluster with `WithLatencyOffset(0)`, or add the `disable_latency_offset=1` argument to a LogsQL query. Looking up a trace by its ID does not depend on the offset.
- **Trace ID index.** A trace can be looked up by its ID only once its ID is in the trace ID index, which the storage nodes write up to 20 seconds after the trace arrives (`-insert.indexFlushInterval`). Until then, the Jaeger lookup (`/select/jaeger/api/traces/<trace_id>`) returns `404 Not Found`, and the Tempo lookup (`/select/tempo/api/traces/<trace_id>`) returns `200 OK` with empty `batches`, as for an unknown trace ID: retry until the response contains the trace. Start VTSingle, VTCluster or the VTStorage nodes with `WithIndexFlushInterval(time.Second)` to find a flushed trace by its ID within a few seconds.

### Sending logs and spans

VictoriaLogs and vlagent accept JSON lines, one JSON object per line, at `/insert/jsonline`. Send the body with a content type such as `application/stream+json`: with `application/x-www-form-urlencoded` or `multipart/form-data`, which some HTTP clients use by default, they parse the body as a form and store or forward nothing, while still responding with `200 OK`. Their OpenTelemetry logs endpoint (`/insert/opentelemetry/v1/logs`) accepts protobuf only, and the Loki push API of VictoriaLogs (`/insert/loki/api/v1/push`) needs `Content-Type: application/json` for JSON.

VictoriaTraces and vtagent accept OpenTelemetry traces at `/insert/opentelemetry/v1/traces`, in protobuf (`Content-Type: application/x-protobuf`) or JSON (`Content-Type: application/json`). The `OTLPTracesURL` methods return this full URL: pass it to an exporter that takes the URL of the traces endpoint, e.g. with `otlptracehttp.WithEndpointURL` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`. An exporter that appends `/v1/traces` to a base URL, e.g. one configured with `OTEL_EXPORTER_OTLP_ENDPOINT`, needs `<endpoint>/insert/opentelemetry`.

## Common Testcontainers options

The `Run` function of every package except the cluster packages accepts the common Testcontainers options next to the options of the package. A cluster accepts them through the customizers of each role, see [Clusters](#clusters).

{% include "../features/common_functional_options_list.md" %}

## VMSingle

The `vmsingle` package starts single-node VictoriaMetrics, a time series database compatible with the Prometheus querying API. It accepts Prometheus remote write, the Prometheus text format, InfluxDB line protocol, OpenTelemetry and other protocols on its HTTP port.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes port `8428/tcp`. By default, `Run` waits for `/health` to return `200 OK`, or for the container to exit in [dry-run mode](#vmsingle-withdryrun).

#### Image

`vmsingle.Run(context.Background(), "victoriametrics/victoria-metrics:v1.158.0")`

### Container Options

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `1M` and the minimum is one day: with a smaller value VictoriaMetrics exits at startup.

#### WithLatencyOffset

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithLatencyOffset(d time.Duration)` sets the `-search.latencyOffset` flag: `/api/v1/query` and `/api/v1/query_range` hide the samples newer than `now-d`. The upstream default is `30s`, and `0` stops hiding the freshly ingested samples. `d` must not be negative.

#### WithDedupMinScrapeInterval

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDedupMinScrapeInterval(d time.Duration)` sets the `-dedup.minScrapeInterval` flag: VictoriaMetrics keeps only the last sample of each series in every interval of `d`. Zero, the upstream default, disables deduplication. `d` must not be negative.

#### WithScrapeConfig {: #vmsingle-withscrapeconfig }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithScrapeConfig(r io.Reader)` copies a Prometheus-compatible scrape configuration to `/etc/victoriametrics/scrape.yml` and sets the `-promscrape.config` flag, which enables scraping. The targets are resolved inside the container, where `localhost:8428` is VictoriaMetrics itself. A field that VictoriaMetrics does not know makes it exit at startup, unless you also pass `testcontainers.WithCmdArgs("-promscrape.config.strictParse=false")`.

#### WithScrapeConfigFile

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithScrapeConfigFile(path string)` is `WithScrapeConfig` for a file on the host.

#### WithRelabelConfig {: #vmsingle-withrelabelconfig }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRelabelConfig(r io.Reader)` copies relabeling rules to `/etc/victoriametrics/relabel.yml` and sets the `-relabelConfig` flag, which applies them to every ingested sample. The rules are a list of Prometheus-compatible `relabel_configs` entries, with the [VictoriaMetrics extensions](https://docs.victoriametrics.com/victoriametrics/relabeling/). Invalid rules make VictoriaMetrics exit at startup: check them with [WithDryRun](#vmsingle-withdryrun).

#### WithRelabelConfigFile

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRelabelConfigFile(path string)` is `WithRelabelConfig` for a file on the host.

#### WithDryRun {: #vmsingle-withdryrun }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDryRun()` enables a [dry run](#dry-runs). VictoriaMetrics checks the files configured with [WithScrapeConfig](#vmsingle-withscrapeconfig), [WithRelabelConfig](#vmsingle-withrelabelconfig) and `-streamAggr.config`.

#### WithDisableCache

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDisableCache()` sets the `-search.disableCache` flag, which turns off the cache of query responses. Use it when a test queries samples with historical timestamps right after it backfills them.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag: VictoriaMetrics forwards the alerting API requests, such as `/api/v1/rules`, to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the HTTP API as reachable from the host, in the form `http://host:port`. It serves ingestion, e.g. `/api/v1/import/prometheus`, and the Prometheus querying API, e.g. `/api/v1/query`.

#### RemoteWriteURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`RemoteWriteURL(ctx)` returns the URL of the Prometheus remote write endpoint as reachable from the host, in the form `http://host:port/api/v1/write`.

#### ForceFlush {: #vmsingle-forceflush }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the samples ingested before the call searchable. One call is enough. A query can still miss a flushed sample because of the latency offset or the rounding of the query time: see [Fresh metrics](#fresh-metrics-victoriametrics).

### Examples

#### Ingest, flush and query

This example ingests a sample in the Prometheus text format, timestamped five seconds in the past, calls `ForceFlush`, and reads the sample back with an instant query that passes `latency_offset=1ms`.

<!--codeinclude-->
[Ingest, flush and query](../../modules/victoriastack/vmsingle/examples_test.go) inside_block:forceFlush
<!--/codeinclude-->

#### Validate a configuration

This example checks relabeling rules with [WithDryRun](#vmsingle-withdryrun): `Run` returns an error if VictoriaMetrics rejects them.

<!--codeinclude-->
[Validate a configuration](../../modules/victoriastack/vmsingle/examples_test.go) inside_block:validateConfig
<!--/codeinclude-->

## VMCluster

The `vmcluster` package starts the cluster version of VictoriaMetrics: vmstorage nodes that store the data, vminsert nodes that accept it and spread it across the storage nodes, and vmselect nodes that run the queries. The cluster is multi-tenant, so its URL methods take a tenant.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The vmstorage, vminsert and vmselect containers expose the HTTP ports `8482/tcp`, `8480/tcp` and `8481/tcp`. `Run` waits until `/health` of every node returns `200 OK`. vminsert and vmselect answer `/health` before they can reach the vmstorage nodes, so `Run` also waits until the `/metrics` page of every vminsert node shows that the node has connected to every storage node in its final configuration (as in [VMInsert](#vminsert)), and until the labels API of every vmselect node (`/select/0/prometheus/api/v1/labels`) returns a successful, non-partial response.

The `-storageNode` flag that `Run` adds lists the vmstorage nodes with port `8400` on the vminsert nodes and port `8401` on the vmselect nodes, e.g. `-storageNode=vmstorage-0:8400,vmstorage-1:8400`. Write it this way if you replace the command of a role with `testcontainers.WithCmd`.

#### Image

Use matching versions of the vmstorage, vminsert and vmselect images.

```golang
vmcluster.Run(context.Background(),
    "victoriametrics/vmstorage:v1.158.0-cluster",
    "victoriametrics/vminsert:v1.158.0-cluster",
    "victoriametrics/vmselect:v1.158.0-cluster",
)
```

### Cluster Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(n int)` sets the number of vmstorage nodes. vminsert spreads the time series across them.

#### WithInsertNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithInsertNodes(n int)` sets the number of vminsert nodes.

#### WithSelectNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithSelectNodes(n int)` sets the number of vmselect nodes.

#### WithReplicationFactor

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithReplicationFactor(rf int)` sets `-replicationFactor` on vminsert and vmselect. vminsert writes each sample to `rf` distinct storage nodes. vmselect can return complete responses while up to `rf-1` storage nodes are unavailable. The upstream default is `1`. Choose a factor between `1` and the number of storage nodes. To merge replicated samples, also pass `vmcluster.WithDedupMinScrapeInterval(time.Millisecond)`.

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag of every vmstorage node, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `1M` and the minimum is one day: with a smaller value the vmstorage nodes exit at startup.

!!!warning
    Samples with timestamps older than the retention period are dropped, while the ingestion request still succeeds. Give backfilled samples timestamps inside the retention period.

#### WithLatencyOffset

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithLatencyOffset(d time.Duration)` sets the `-search.latencyOffset` flag of every vmselect node: `/api/v1/query` and `/api/v1/query_range` hide the samples newer than `now-d`. The upstream default is `30s`, and `0` stops hiding the freshly ingested samples. `d` must not be negative.

#### WithDedupMinScrapeInterval {: #vmcluster-withdedupminscrapeinterval }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDedupMinScrapeInterval(d time.Duration)` sets the `-dedup.minScrapeInterval` flag of every vmstorage and vmselect node, as recommended upstream: VictoriaMetrics keeps only the last sample of each series in every interval of `d`. Zero, the upstream default, disables deduplication. `d` must not be negative.

#### WithDisableCache

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDisableCache()` sets the `-search.disableCache` flag of every vmselect node, which turns off the cache of query responses. Use it when a test queries samples with historical timestamps right after it backfills them.

#### WithDisableRerouting

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDisableRerouting()` sets `-disableRerouting` on every vminsert node. The slowest vmstorage node then limits the ingestion rate because vminsert keeps sending samples to it. A replication factor greater than `1` also disables rerouting around slow nodes.

#### WithDisableReroutingOnUnavailable

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDisableReroutingOnUnavailable()` sets the `-disableReroutingOnUnavailable` flag of every vminsert node: vminsert no longer reroutes samples away from the unavailable vmstorage nodes, so the ingestion stops while a vmstorage node is unavailable.

#### WithVMStorageCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMStorageCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vmstorage node, e.g. `vmcluster.WithVMStorageCustomizers(testcontainers.WithCmdArgs("-loggerLevel=WARN"))`.

#### WithVMInsertCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMInsertCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vminsert node, e.g. `vmcluster.WithVMInsertCustomizers(testcontainers.WithCmdArgs("-maxLabelsPerTimeseries=50"))`. The options of the `vminsert` package are customizers too: e.g. `vmcluster.WithVMInsertCustomizers(vminsert.WithRelabelConfigFile("testdata/relabel.yml"))` relabels every sample that the cluster ingests. The same `WithRelabelConfig` option can also supply rules to every vminsert node.

#### WithVMSelectCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMSelectCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vmselect node, e.g. `vmcluster.WithVMSelectCustomizers(testcontainers.WithCmdArgs("-search.maxSeries=1000"))`.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag of every vmselect node: vmselect forwards the alerting API requests, such as `/select/<tenant>/prometheus/api/v1/rules`, to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Cluster Methods

#### InsertURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InsertURL(ctx, tenant)` returns the base URL of the Prometheus API of the first vminsert node for a [tenant](#tenants) as reachable from the host, in the form `http://host:port/insert/<tenant>/prometheus`. Append the path of an ingestion API, e.g. `/api/v1/import/prometheus`.

#### RemoteWriteURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`RemoteWriteURL(ctx, tenant)` returns the URL of the Prometheus remote write endpoint of the first vminsert node for a tenant as reachable from the host, in the form `http://host:port/insert/<tenant>/prometheus/api/v1/write`.

#### SelectURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`SelectURL(ctx, tenant)` returns the base URL of the Prometheus querying API of the first vmselect node for a tenant as reachable from the host, in the form `http://host:port/select/<tenant>/prometheus`. Append the path of a querying API, e.g. `/api/v1/query` or `/api/v1/export`, or use it as the address of a Prometheus API client.

#### InternalInsertURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InternalInsertURL(tenant)` returns `http://vminsert:8480/insert/<tenant>/prometheus`, the URL of the shared alias of the vminsert nodes, for containers attached to `Network()`, e.g. with `/api/v1/write` appended as the `-remoteWrite.url` of vmagent.

#### InternalSelectURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InternalSelectURL(tenant)` returns `http://vmselect:8481/select/<tenant>/prometheus`, the URL of the shared alias of the vmselect nodes, for containers attached to `Network()`, e.g. as the `-datasource.url` of vmalert.

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` flushes every vmstorage node. Call it together with the query in a retry loop: see [Fresh metrics](#fresh-metrics-victoriametrics).

#### VMStorages, VMInserts, VMInsert, VMSelects and VMSelect

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`VMStorages()`, `VMInserts()` and `VMSelects()` return the containers of each role, in the order of their network aliases. `VMInsert()` and `VMSelect()` return the first node of their role, the one behind the host URL methods.

#### Network

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Network()` returns the Docker network of the cluster, to attach other containers to.

#### Terminate

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Terminate(ctx)` stops and removes the containers of the cluster, and then its network.

### Examples

#### Run a VictoriaMetrics cluster

This example starts a cluster with two vmstorage nodes and a replication factor of `2`, so that each storage node holds a copy of every sample.

<!--codeinclude-->
[Run a VictoriaMetrics cluster](../../modules/victoriastack/vmcluster/examples_test.go) inside_block:runVMCluster
<!--/codeinclude-->

#### Insert and select

This example starts a cluster without options, ingests a sample in the Prometheus text format into the tenant `1:2` through vminsert, and reads it back through vmselect with an [instant query](#instant-query-helper) that passes `latency_offset=1ms`, calling `ForceFlush` before each attempt until the sample appears.

<!--codeinclude-->
[Start a cluster](../../modules/victoriastack/vmcluster/examples_test.go) inside_block:runDefaultVMCluster
[Insert and select](../../modules/victoriastack/vmcluster/examples_test.go) inside_block:clusterInsertAndSelect
<!--/codeinclude-->

## VMStorage

The `vmstorage` package starts a standalone vmstorage node, which stores the samples that [VMInsert](#vminsert) nodes write and [VMSelect](#vmselect) nodes query in a VictoriaMetrics cluster. See [Standalone cluster nodes](#standalone-cluster-nodes).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `8482/tcp`. `Run` waits until `/health` returns `200 OK`.

vmstorage accepts the connections of vminsert on port `8400` and those of vmselect on port `8401` (the `-vminsertAddr` and `-vmselectAddr` flags). These ports are not exposed to the host: give `<alias>:8400` to `vminsert.WithStorageNodes` and `<alias>:8401` to `vmselect.WithStorageNodes`.

#### Image

`vmstorage.Run(context.Background(), "victoriametrics/vmstorage:v1.158.0-cluster")`

### Container Options

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `1M` and the minimum is one day: with a smaller value vmstorage exits at startup.

!!!warning
    Samples with timestamps older than the retention period are dropped, while the ingestion request still succeeds. Give backfilled samples timestamps inside the retention period.

#### WithDedupMinScrapeInterval

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDedupMinScrapeInterval(d time.Duration)` sets the `-dedup.minScrapeInterval` flag: vmstorage keeps only the last sample of each series in every interval of `d`, and removes the other samples from the stored data during background merges. Set the same value on vmselect, as recommended upstream: it removes the other samples from the query results. Zero, the upstream default, disables deduplication. `d` must not be negative.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vmstorage HTTP API as reachable from the host, in the form `http://host:port`. vmstorage serves no ingestion or querying API there, only service endpoints such as `/metrics`, `/flags` and `/internal/force_flush`.

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the samples that the node has received searchable. Call it together with the query in a retry loop, because vminsert sends the samples in the background: see [Fresh metrics](#fresh-metrics-victoriametrics).

### Examples

#### Run a VMStorage container

This example creates a network, starts a vmstorage node with the network alias `vmstorage-0` and a retention period of one day, and calls `ForceFlush` on it. The [VMSelect](#vmselect) examples write samples through vminsert and read them back through vmselect.

<!--codeinclude-->
[Run a VMStorage container](../../modules/victoriastack/vmstorage/examples_test.go) inside_block:runVMStorage
[Force flush](../../modules/victoriastack/vmstorage/examples_test.go) inside_block:vmstorageForceFlush
<!--/codeinclude-->

## VMInsert

The `vminsert` package starts a standalone vminsert node, which accepts samples and spreads them across its storage nodes. It supports the ingestion protocols of single-node VictoriaMetrics, such as Prometheus remote write, the Prometheus text format, InfluxDB line protocol and OpenTelemetry, under URLs that name the tenant.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `8480/tcp`. `Run` waits until `/health` returns `200 OK`. vminsert answers `/health` before it can reach its storage nodes, so `Run` also waits until `/metrics` shows that vminsert has connected to every configured storage node.

vminsert needs at least one storage node, see [Standalone cluster nodes](#standalone-cluster-nodes). A storage node is a vmstorage node at port `8400`, or a lower-level vminsert node started with [WithClusterNativeListenAddr](#vminsert-withclusternativelistenaddr).

#### Image

The [startup example](#run-a-vminsert-container) runs `victoriametrics/vminsert:v1.158.0-cluster` and the storage node on a shared Docker network so `vminsert` can reach `vmstorage-0:8400`.

### Container Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(addrs ...string)` adds one `-storageNode` flag per address, e.g. `vminsert.WithStorageNodes("vmstorage-0:8400")`. Without a port, vminsert uses `8400`.

#### WithReplicationFactor

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithReplicationFactor(rf int)` sets `-replicationFactor` so vminsert writes each sample to `rf` distinct storage nodes. The upstream default is `1`, and `rf` must be at least `1`. Configure the matching factor on readers with `vmselect.WithReplicationFactor(rf)`. To merge replicated samples in query results, also set `vmselect.WithDedupMinScrapeInterval(time.Millisecond)`.

#### WithClusterNativeListenAddr {: #vminsert-withclusternativelistenaddr }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithClusterNativeListenAddr(addr string)` sets the `-clusternativeListenAddr` flag: the TCP address on which vminsert accepts the samples of top-level vminsert nodes, in a [multi-level cluster setup](#multi-level-cluster-setup-victoriametrics). Use `":8400"`, the port on which vmstorage accepts the connections of vminsert: the node then looks like a vmstorage node to the top-level vminsert. The listener is off by default, and `Run` does not expose its port to the host. The address must not be empty.

#### WithDisableRerouting

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDisableRerouting()` sets `-disableRerouting`. The slowest storage node then limits the ingestion rate because vminsert keeps sending samples to it. A replication factor greater than `1` also disables rerouting around slow nodes.

#### WithDisableReroutingOnUnavailable

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDisableReroutingOnUnavailable()` sets the `-disableReroutingOnUnavailable` flag: vminsert no longer reroutes samples away from the unavailable storage nodes, so the ingestion stops while a storage node is unavailable.

#### WithRelabelConfig

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRelabelConfig(r io.Reader)` copies relabeling rules to `/etc/victoriametrics/relabel.yml` and sets the `-relabelConfig` flag, which applies them to every ingested sample. The rules are a list of Prometheus-compatible `relabel_configs` entries, with the [VictoriaMetrics extensions](https://docs.victoriametrics.com/victoriametrics/relabeling/). Invalid rules make vminsert exit at startup.

#### WithRelabelConfigFile

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRelabelConfigFile(path string)` is `WithRelabelConfig` for a file on the host.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vminsert HTTP API as reachable from the host, in the form `http://host:port`. It serves `/health`, `/metrics` and `/flags`, and the ingestion APIs under `/insert/<tenant>/`: see [InsertURL](#vminsert-inserturl).

#### InsertURL {: #vminsert-inserturl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InsertURL(ctx, tenant)` returns the base URL of the Prometheus API of vminsert for a [tenant](#tenants) as reachable from the host, in the form `http://host:port/insert/<tenant>/prometheus`. Append the path of an ingestion API, e.g. `/api/v1/import/prometheus`. InfluxDB line protocol and OpenTelemetry are served outside this base URL, at `/insert/<tenant>/influx/write` and `/insert/<tenant>/opentelemetry/v1/metrics`.

#### RemoteWriteURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`RemoteWriteURL(ctx, tenant)` returns the URL of the Prometheus remote write endpoint of vminsert for a tenant as reachable from the host, in the form `http://host:port/insert/<tenant>/prometheus/api/v1/write`. A vmagent on the same network as a vminsert node with the alias `vminsert` uses e.g. `http://vminsert:8480/insert/0/prometheus/api/v1/write` as its `-remoteWrite.url`.

### Multi-level cluster setup (VictoriaMetrics)

In a VictoriaMetrics multi-level cluster setup, a lower-level vminsert or vmselect node accepts the connections of the top-level nodes on the port that vmstorage uses for them, so that it looks like a vmstorage node:

- Start each lower-level vminsert node with `WithClusterNativeListenAddr(":8400")`, and each lower-level vmselect node with `vmselect.WithClusterNativeListenAddr(":8401")`.
- Give their aliases to the top-level nodes, e.g. `WithStorageNodes("az1-vminsert:8400", "az2-vminsert:8400")` and `vmselect.WithStorageNodes("az1-vmselect:8401", "az2-vmselect:8401")`.

With `WithReplicationFactor(2)`, a top-level vminsert writes a copy of every sample to each of two lower-level clusters. The example uses `vmselect.WithReplicationFactor(2)` for the top-level reader and `vmselect.WithDedupMinScrapeInterval(time.Millisecond)` to return one copy. To read fresh samples, flush every lower-level vmstorage node before each query attempt. See [Fresh metrics](#fresh-metrics-victoriametrics).

### Examples

#### Run a VMInsert container

This example creates a network, starts a vmstorage node with the network alias `vmstorage-0`, and starts vminsert with this storage node.

<!--codeinclude-->
[Run a VMInsert container](../../modules/victoriastack/vminsert/examples_test.go) inside_block:runVMInsert
<!--/codeinclude-->

#### Multi-level cluster (VictoriaMetrics)

This example starts two lower-level clusters, `az1` and `az2`, each of a vmstorage, a vminsert and a vmselect node. On top of them it starts a vminsert node that writes a copy of every sample to both zones, and a vmselect node that queries both zones and removes the copies. It ingests a sample through the top-level vminsert, and uses the [instant query helper](#instant-query-helper) to read it back from each zone and the top-level vmselect, flushing every vmstorage node before each attempt.

<!--codeinclude-->
[Multi-level cluster](../../modules/victoriastack/vminsert/examples_test.go) inside_block:multiLevelCluster
[Insert and select](../../modules/victoriastack/vminsert/examples_test.go) inside_block:multiLevelInsertAndSelect
<!--/codeinclude-->

## VMSelect

The `vmselect` package starts a standalone vmselect node, which runs queries against its storage nodes. It serves the Prometheus querying API, with PromQL and MetricsQL, under URLs that name the tenant.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `8481/tcp`. `Run` waits until `/health` returns `200 OK`. vmselect answers `/health` before it can reach its storage nodes, so `Run` also waits until the labels API of tenant `0` (`/select/0/prometheus/api/v1/labels`) returns a successful response that is not partial. With a [replication factor](#vmselect-withreplicationfactor) `rf` greater than `1`, a response is not partial while up to `rf-1` storage nodes are unreachable, so `Run` does not wait for all of them.

vmselect needs at least one storage node, see [Standalone cluster nodes](#standalone-cluster-nodes). A storage node is a vmstorage node at port `8401`, or a lower-level vmselect node started with [WithClusterNativeListenAddr](#vmselect-withclusternativelistenaddr).

#### Image

The [startup example](#run-a-vmselect-container) runs `victoriametrics/vmselect:v1.158.0-cluster` and the storage node on a shared Docker network so `vmselect` can reach `vmstorage-0:8401`.

### Container Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(addrs ...string)` adds one `-storageNode` flag per address, e.g. `vmselect.WithStorageNodes("vmstorage-0:8401")`. Without a port, vmselect uses `8401`.

#### WithReplicationFactor {: #vmselect-withreplicationfactor }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithReplicationFactor(rf int)` sets `-replicationFactor` to match the number of copies written by vminsert. vmselect can return complete responses while up to `rf-1` storage nodes are unavailable. The upstream default is `1`, and `rf` must be at least `1`. Each call replaces earlier replication factors, including per-group values. Set the deduplication interval independently with [WithDedupMinScrapeInterval](#vmselect-withdedupminscrapeinterval).

#### WithClusterNativeListenAddr {: #vmselect-withclusternativelistenaddr }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithClusterNativeListenAddr(addr string)` sets the `-clusternativeListenAddr` flag: the TCP address on which vmselect accepts the queries of top-level vmselect nodes, in a [multi-level cluster setup](#multi-level-cluster-setup-victoriametrics). Use `":8401"`, the port on which vmstorage accepts the connections of vmselect: the node then looks like a vmstorage node to the top-level vmselect. The listener is off by default, and `Run` does not expose its port to the host. The address must not be empty.

#### WithLatencyOffset

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithLatencyOffset(d time.Duration)` sets the `-search.latencyOffset` flag: `/api/v1/query` and `/api/v1/query_range` hide the samples newer than `now-d`. The upstream default is `30s`, and `0` stops hiding the freshly ingested samples. `d` must not be negative.

#### WithDedupMinScrapeInterval {: #vmselect-withdedupminscrapeinterval }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDedupMinScrapeInterval(d time.Duration)` sets the `-dedup.minScrapeInterval` flag: vmselect keeps only the last sample of each series in every interval of `d` in the query results. Set the same value on vmstorage, as recommended upstream: it removes the other samples from the stored data during background merges. Zero, the upstream default, disables deduplication. `d` must not be negative.

#### WithDisableCache

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDisableCache()` sets the `-search.disableCache` flag, which turns off the cache of query responses. Use it when a test queries samples with historical timestamps right after it backfills them.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag: vmselect forwards the alerting API requests, such as `/select/<tenant>/prometheus/api/v1/rules`, to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vmselect HTTP API as reachable from the host, in the form `http://host:port`. It serves `/health`, `/metrics` and `/flags`, and the querying APIs under `/select/<tenant>/`: see [SelectURL](#vmselect-selecturl).

#### SelectURL {: #vmselect-selecturl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`SelectURL(ctx, tenant)` returns the base URL of the Prometheus querying API of vmselect for a [tenant](#tenants) as reachable from the host, in the form `http://host:port/select/<tenant>/prometheus`. Append the path of a querying API, e.g. `/api/v1/query` or `/api/v1/export`. A vmalert on the same network as a vmselect node with the alias `vmselect` uses e.g. `http://vmselect:8481/select/0/prometheus` as its `-datasource.url`. To read freshly ingested samples, see [Fresh metrics](#fresh-metrics-victoriametrics).

### Examples

#### Run a VMSelect container

This example creates a network, starts a vmstorage node with the network alias `vmstorage-0`, and starts vmselect with this storage node and a zero latency offset.

<!--codeinclude-->
[Run a VMSelect container](../../modules/victoriastack/vmselect/examples_test.go) inside_block:runVMSelect
<!--/codeinclude-->

#### Insert and select

This example starts a vmstorage, a vminsert and a vmselect node on one network. It ingests a sample in the Prometheus text format into tenant `1:2` through vminsert, and reads it back through vmselect with an [instant query](#instant-query-helper) that passes `latency_offset=1ms`, flushing the vmstorage node before each attempt. The [VMInsert](#vminsert) examples show a multi-level cluster.

<!--codeinclude-->
[Run the nodes](../../modules/victoriastack/vmselect/examples_test.go) inside_block:runOneLevelCluster
[Insert and select](../../modules/victoriastack/vmselect/examples_test.go) inside_block:oneLevelInsertAndSelect
<!--/codeinclude-->

## VMAgent

The `vmagent` package starts vmagent, the VictoriaMetrics agent, which scrapes Prometheus-compatible targets and accepts pushed metrics, and forwards them to one or more storages that accept Prometheus remote write, such as [VMSingle](#vmsingle) or [VMCluster](#vmcluster). vmagent has no query API: read the data back from the storage it forwards them to, see [Fresh metrics](#fresh-metrics-victoriametrics).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes port `8429/tcp`. By default, `Run` waits for `/ready` to return `200 OK`, or for the container to exit in [dry-run mode](#vmagent-withdryrun). vmagent answers `/ready` once it has finished the first service discovery of its scrape configuration.

`Run` does not wait for the remote write URLs to be reachable: vmagent buffers the data and retries sending them. The delay between two attempts starts at one second and doubles after each failure, up to one minute, so start the storage before the agent.

vmagent needs at least one remote write URL: set it with [WithRemoteWriteURL](#vmagent-withremotewriteurl), with a `-remoteWrite.url` flag passed with `testcontainers.WithCmdArgs`, or with the `remoteWrite_url` environment variable when the `-envflag.enable` flag is set. A dry run needs none.

#### Image

Use `victoriametrics/vmagent:v1.158.0`. The [example](#forward-metrics-to-vmsingle) starts the remote write target on the same Docker network and configures `vmagent` to reach it.

### Container Options

#### WithRemoteWriteURL {: #vmagent-withremotewriteurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRemoteWriteURL(urls ...string)` adds one `-remoteWrite.url` flag per URL, and vmagent sends all the data to each of them. Each URL is the full URL of a Prometheus remote write endpoint, which for VictoriaMetrics ends with `/api/v1/write`: e.g. `http://vmsingle:8428/api/v1/write` for a VMSingle container with the network alias `vmsingle`, or `cluster.InternalInsertURL(tenant) + "/api/v1/write"` for a VMCluster. At least one URL must be given, and no URL may be empty.

!!!warning
    If the storage rejects the data with `400 Bad Request`, `409 Conflict` or `415 Unsupported Media Type`, e.g. because the path of the URL is wrong, vmagent drops the data, while the request that brought them to vmagent has already succeeded. After any other error, vmagent keeps the data and retries. Count the drops with the `vmagent_remotewrite_packets_dropped_total` metric.

#### WithRemoteWriteLabels

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRemoteWriteLabels(labels map[string]string)` adds one `-remoteWrite.label` flag per label: vmagent adds the labels to every series it sends to the remote write URLs, scraped or pushed. E.g. `vmagent.WithRemoteWriteLabels(map[string]string{"env": "test"})`. A label name must not be empty or contain `=`.

#### WithScrapeConfig {: #vmagent-withscrapeconfig }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithScrapeConfig(r io.Reader)` copies a Prometheus-compatible scrape configuration to `/etc/vmagent/scrape.yml` and sets the `-promscrape.config` flag, which enables scraping. The targets are resolved inside the container, where `localhost:8429` is vmagent itself. A field that vmagent does not know makes it exit at startup, unless you also pass `testcontainers.WithCmdArgs("-promscrape.config.strictParse=false")`.

#### WithScrapeConfigFile

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithScrapeConfigFile(path string)` is `WithScrapeConfig` for a file on the host.

#### WithDryRun {: #vmagent-withdryrun }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDryRun()` enables a [dry run](#dry-runs). vmagent checks its [scrape configuration](#vmagent-withscrapeconfig) and the files configured with `-remoteWrite.relabelConfig`, `-remoteWrite.urlRelabelConfig` and `-remoteWrite.streamAggr.config`.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vmagent HTTP API as reachable from the host, in the form `http://host:port`. It serves ingestion, e.g. `/api/v1/import/prometheus` and `/influx/write`, the scrape targets and their health at `/api/v1/targets`, and the metrics of vmagent at `/metrics`.

#### RemoteWriteURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`RemoteWriteURL(ctx)` returns the URL of the Prometheus remote write endpoint of vmagent as reachable from the host, in the form `http://host:port/api/v1/write`. It is the URL to push data to, not one of the URLs of [WithRemoteWriteURL](#vmagent-withremotewriteurl).

### Examples

#### Run a VMAgent container

This example starts vmagent with a remote write URL and the `env=test` label. Nothing listens at the URL, which does not keep vmagent from starting.

<!--codeinclude-->
[Run a VMAgent container](../../modules/victoriastack/vmagent/examples_test.go) inside_block:runVMAgentContainer
<!--/codeinclude-->

#### Forward metrics to VMSingle

This example starts VMSingle and vmagent on one network, pushes a sample to vmagent, and calls `ForceFlush` and an [instant query](#instant-query-helper) on VMSingle in a retry loop until the sample arrives with the `env=test` label.

<!--codeinclude-->
[Forward metrics to VMSingle](../../modules/victoriastack/vmagent/examples_test.go) inside_block:vmagentRemoteWrite
[importPrometheus helper](../../modules/victoriastack/vmagent/examples_test.go) inside_block:importPrometheusHelper
<!--/codeinclude-->

#### Scrape its own metrics

This example starts vmagent with a scrape configuration in which vmagent scrapes its own metrics at `localhost:8429` every second.

<!--codeinclude-->
[Scrape its own metrics](../../modules/victoriastack/vmagent/examples_test.go) inside_block:vmagentScrapeConfig
<!--/codeinclude-->

## VMAlert

The `vmalert` package starts [vmalert](https://docs.victoriametrics.com/victoriametrics/vmalert/), which evaluates alerting and recording rules against metrics, logs, or traces. It sends firing alerts to notifiers such as [Alertmanager](#alertmanager) and can write recording rule results and alert state to a Prometheus remote write endpoint.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes port `8880/tcp`. By default, `Run` waits for `/health` to return `200 OK`. In [dry-run](#vmalert-withdryrun) or [replay](#withreplay) mode, it waits for vmalert to exit. The final flag values determine the mode. An explicit `testcontainers.WithWaitStrategy` replaces the default wait in any mode.

vmalert loads its rule files before it serves HTTP. An invalid expression or a recording rule without a remote write URL makes startup fail.

vmalert needs a datasource URL: set it with [WithDatasourceURL](#withdatasourceurl), with a `-datasource.url` flag passed with `testcontainers.WithCmdArgs`, or with the `datasource_url` environment variable when the `-envflag.enable` flag is set. A dry run needs a rule file instead, and a replay also needs a remote write URL.

The datasource, remote write, remote read, and notifier URL options accept container environment placeholders such as `http://%{DS_HOST}:8428`. vmalert expands them at startup. You can set the variable with `testcontainers.WithEnv` before or after the URL option. The expanded value must be an absolute HTTP or HTTPS URL with a host.

When serving alerting rules, configure delivery with `WithNotifierURL` or `-notifier.config`. To evaluate those rules without sending notifications, pass `testcontainers.WithCmdArgs("-notifier.blackhole")` explicitly. Dry runs and replays skip notifier initialization.

`Run` can return before the first evaluation. vmalert delays each group's first evaluation by a random time of up to its interval, capped by `-group.maxStartDelay` (`5m` by default). Use `interval: 1s` or [WithEvaluationInterval](#withevaluationinterval) for a shorter interval in tests. If the test reads recording rule results from VictoriaMetrics, allow for the [ingestion delay](#reading-freshly-ingested-data).

With a VictoriaMetrics datasource, vmalert evaluates rules at the current time minus `-rule.evalDelay` (`30s` by default), and VictoriaMetrics hides the most recent 30 seconds of samples (`-search.latencyOffset`). To let rules see new samples sooner, pass `testcontainers.WithCmdArgs("-rule.evalDelay=0")` and start VictoriaMetrics with `WithLatencyOffset(0)`.

#### Image

Use `victoriametrics/vmalert:v1.158.0`. The [example](#rules-against-vmsingle) shows how to reach a VMSingle datasource from vmalert over a shared network.

### Container Options

#### WithDatasourceURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDatasourceURL(url string)` sets `-datasource.url` to the backend that evaluates the rule queries. For VictoriaMetrics, use a URL such as `http://vmsingle:8428` or `http://vmselect:8481/select/0/prometheus`. For LogsQL rules, use the VictoriaLogs or VictoriaTraces base URL, such as `http://vlsingle:9428` or `http://vtsingle:10428`. Supply an absolute `http` or `https` URL with a host.

#### WithRemoteWriteURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRemoteWriteURL(url string)` sets the `-remoteWrite.url` flag: vmalert writes the results of the recording rules and the state of the alerts (the `ALERTS` and `ALERTS_FOR_STATE` series) to this URL through Prometheus remote write. vmalert appends `/api/v1/write` to it, so pass a base URL, e.g. `http://vmsingle:8428`, or `http://vminsert:8480/insert/0/prometheus` for a VictoriaMetrics cluster. Supply an absolute `http` or `https` URL with a host.

#### WithRemoteReadURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRemoteReadURL(url string)` sets the `-remoteRead.url` flag: at startup, vmalert restores the state of the alerting rules with a `for` duration from the `ALERTS_FOR_STATE` series at this URL. Supply an absolute `http` or `https` URL with a host.

#### WithNotifierURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithNotifierURL(urls ...string)` adds one `-notifier.url` flag per URL: vmalert sends the firing alerts to the Alertmanager at each URL, e.g. `http://alertmanager:9093`. Supply at least one absolute `http` or `https` URL with a host.

#### WithRules

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRules(r io.Reader)` copies a rule file to `/etc/vmalert/rules/rules-<N>.yml` and adds a `-rule` flag with its path. The file is a Prometheus rule file: a `groups` list of alerting and recording rules. Each call adds one file and skips names already assigned to files in the request. The reader must be non-nil.

#### WithRuleFiles

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRuleFiles(paths ...string)` adds one rule file per host path. Supply at least one path to an existing regular file.

#### WithEvaluationInterval

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithEvaluationInterval(d time.Duration)` sets the `-evaluationInterval` flag: how often vmalert evaluates the rule groups that do not set their own `interval`. The upstream default is `1m`. `d` must be positive.

#### WithExternalLabels

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithExternalLabels(labels map[string]string)` adds one `-external.label=name=value` flag per label: vmalert adds the labels to the series of the recording rules, to the `ALERTS` and `ALERTS_FOR_STATE` series, and to the alerts it sends. A value may contain commas. A label name must not be empty or contain `=`.

#### WithDryRun {: #vmalert-withdryrun }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDryRun()` enables a [dry run](#dry-runs). vmalert checks its rule files, including the templates and the expressions for each [rule type](#withdefaultruletype).

#### WithReplay

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithReplay(from, to time.Time)` sets `-replay.timeFrom` and `-replay.timeTo`. In [replay mode](https://docs.victoriametrics.com/victoriametrics/vmalert/#rules-backfilling), vmalert evaluates the rules over the requested time range, writes the results via remote write, and exits. Each call sets both bounds and preserves fractional seconds. A zero `to` clears an earlier end time and replays up to the current time. `from` must be non-zero, and any non-zero `to` must be after `from`.

Unless `-dryRun` is enabled, a non-empty `-replay.timeFrom` selects replay mode. With `-envflag.enable`, vmalert can also read this value from `replay_timeFrom`. If a later `testcontainers.WithCmd` removes the replay flags and starts vmalert in server mode, `Run` waits for `/health`.

The default replay wait reports the last log line on failure and has no deadline of its own. Pass a context with a deadline to limit how long `Run` can wait. Adding a strategy with `testcontainers.WithAdditionalWaitStrategy` sets a 60-second deadline for the combined wait. Use `testcontainers.WithAdditionalWaitStrategyAndDeadline` to choose a different deadline. After a successful replay into single-node VictoriaMetrics, call `ForceFlush` once to make the results searchable.

#### WithDefaultRuleType

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDefaultRuleType(ruleType RuleType)` sets `-rule.defaultRuleType` for rule groups that omit the `type` field. The supported types are `RuleTypePrometheus` (PromQL and MetricsQL, the upstream default), `RuleTypeGraphite`, and `RuleTypeVLogs` (LogsQL for [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/vmalert/) or [VictoriaTraces](https://docs.victoriametrics.com/victoriatraces/vmalert/)). The option rejects an empty type. vmalert rejects unknown types when it loads the rules.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vmalert HTTP API as reachable from the host, in the form `http://host:port`. It serves the web UI and the API, e.g. `/api/v1/rules` (the groups and the state of each rule), `/api/v1/alerts` (the active alerts) and `/-/reload` (reloads the rule files).

### Examples

#### Run a VMAlert container

This example starts vmalert with the only option it needs, a datasource URL, at which nothing has to answer: vmalert queries it only to evaluate rules.

<!--codeinclude-->
[Run a VMAlert container](../../modules/victoriastack/vmalert/examples_test.go) inside_block:runVMAlertContainer
<!--/codeinclude-->

#### Rules against VMSingle

This example evaluates a recording rule and an alerting rule against a VMSingle container on the same network, waits until vmalert lists the alert, then flushes and exports the recorded series until it is in VictoriaMetrics.

<!--codeinclude-->
[Rules against VMSingle](../../modules/victoriastack/vmalert/examples_test.go) inside_block:runVMAlertWithVMSingle
[Wait for the alert](../../modules/victoriastack/vmalert/examples_test.go) inside_block:waitForAlert
[Read the recorded series](../../modules/victoriastack/vmalert/examples_test.go) inside_block:recordedSeries
[getJSONInto helper](../../modules/victoriastack/vmalert/examples_test.go) inside_block:getJSONIntoHelper
<!--/codeinclude-->

## Alertmanager

The `alertmanager` package starts the [Prometheus Alertmanager](https://prometheus.io/docs/alerting/latest/alertmanager/), which receives alerts, e.g. from [VMAlert](#vmalert), groups and deduplicates them, and routes notifications to receivers such as webhooks.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `9093/tcp`. `Run` waits until `/-/ready` returns `200 OK`. If an invalid configuration or command line makes Alertmanager exit at startup, the error of `Run` includes the last log line, a logfmt record with escaped quotes, e.g. `err="error loading configuration file: undefined receiver \"missing\" used in route"`.

With no command or configuration options, the container uses the image’s command and bundled configuration. The last of `WithConfig`, `WithConfigFile` and `WithWebhookURL` supplies the configuration. These options copy a file to `/etc/alertmanager/alertmanager.yml` and point Alertmanager at it.

With a configuration option, `WithExternalURL`, or `WithDataRetention`, Alertmanager uses the official image’s config file at `/etc/alertmanager/alertmanager.yml` and stores silences and the notification log in `/alertmanager`. The same defaults apply when a raw command sets `--web.external-url` or `--data.retention`. An explicit `--storage.path` takes precedence. For a volume that already holds state in `/alertmanager/data`, set `--storage.path=/alertmanager/data` to keep using it.

Other raw commands replace the image’s Docker command. To keep the image paths with such a command, include `--config.file=/etc/alertmanager/alertmanager.yml` and `--storage.path=/alertmanager`. To supply a config file at another path, use `testcontainers.WithFiles` and set `--config.file` to that path.

Alertmanager uses two dashes for its flags. Each call to `WithExternalURL` or `WithDataRetention` replaces its previous value. Alertmanager rejects duplicate singleton flags supplied directly in a raw command.

#### Image

`alertmanager.Run(context.Background(), "prom/alertmanager:v0.35.1")`

### Container Options

#### WithConfig {: #alertmanager-withconfig }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithConfig(r io.Reader)` reads an Alertmanager configuration in YAML from `r`. See the [Alertmanager configuration reference](https://prometheus.io/docs/alerting/latest/configuration/). Copy the files that it refers to, such as templates, with `testcontainers.WithFiles`. `r` must not be nil.

#### WithConfigFile {: #alertmanager-withconfigfile }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithConfigFile(path string)` is `WithConfig` for a file on the host.

#### WithWebhookURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithWebhookURL(url string)` generates a configuration that routes alerts to the receiver `webhook` (the `WebhookReceiver` constant) at the supplied HTTP or HTTPS URL. Alertmanager applies its default grouping and notification timings. Use `WithConfig` to choose different timings. For a server on the host such as an `httptest.Server`, use `testcontainers.HostInternal` as the host name together with `testcontainers.WithHostPortAccess(port)`.

#### WithExternalURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithExternalURL(url string)` sets the `--web.external-url` flag: the URL at which users reach Alertmanager, e.g. through a reverse proxy. Alertmanager uses it in links back to itself, including the `externalURL` field in webhook notifications. It must be an absolute `http` or `https` URL.

Alertmanager serves its endpoints under the path of its external URL unless you set `--web.route-prefix`. The readiness check and container methods use the effective prefix.

#### WithDataRetention

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDataRetention(d time.Duration)` sets the `--data.retention` flag: how long Alertmanager keeps the silences and the notification log. The upstream default is `120h`. `d` must be positive.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the Alertmanager HTTP API as reachable from the host, including the configured route prefix. Append `/api/v2/alerts` to list or push alerts, `/api/v2/silences` to manage silences, or `/api/v2/status` to read status.

#### Alerts

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Alerts(ctx)` returns the alerts that Alertmanager has received and that are not resolved, read from `/api/v2/alerts`. Each `Alert` has its `Labels`, `Annotations`, `StartsAt`, `EndsAt`, `UpdatedAt`, `GeneratorURL`, `Fingerprint`, the `Receivers` it is routed to, and a `Status`, whose `State` is `AlertStateActive`, `AlertStateSuppressed` (silenced or inhibited, see `SilencedBy` and `InhibitedBy`) or `AlertStateUnprocessed`. The endpoint does not report the muting by time intervals: an alert muted that way is active.

Senders push their alerts at their own pace, so poll `Alerts` until the expected alerts are there. A response other than `200 OK` is returned as an error.

### Examples

#### Run an Alertmanager container

This example starts Alertmanager with the default configuration.

<!--codeinclude-->
[Run an Alertmanager container](../../modules/victoriastack/alertmanager/examples_test.go) inside_block:runAlertmanagerContainer
<!--/codeinclude-->

#### Alerts from VMAlert

This example starts VMSingle, Alertmanager and vmalert on one network. vmalert sends the alert of an always-firing rule to `http://alertmanager:9093`, set with `vmalert.WithNotifierURL`, and the example polls [Alerts](#alerts) until the alert is there.

<!--codeinclude-->
[Alerts from VMAlert](../../modules/victoriastack/alertmanager/examples_test.go) inside_block:runAlertmanagerWithVMAlert
[Wait for the alerts](../../modules/victoriastack/alertmanager/examples_test.go) inside_block:waitForAlerts
<!--/codeinclude-->

#### Webhook notifications

This example sends the notifications of Alertmanager to an `httptest.Server` on the host with [WithWebhookURL](#withwebhookurl), pushes an alert through `/api/v2/alerts`, and waits for the notification.

<!--codeinclude-->
[Receive webhook notifications](../../modules/victoriastack/alertmanager/examples_test.go) inside_block:receiveWebhookNotifications
[Push an alert](../../modules/victoriastack/alertmanager/examples_test.go) inside_block:pushAlert
<!--/codeinclude-->

## VMAuth

The `vmauth` package starts an [authenticating HTTP proxy and load balancer](https://docs.victoriametrics.com/victoriastack/access-control/). vmauth can route requests to VictoriaMetrics, VictoriaLogs, or VictoriaTraces based on the user's basic auth credentials or bearer token.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes port `8427/tcp`. By default, `Run` waits for `/health` to return `200 OK`, or for the container to exit in [dry-run mode](#vmauth-withdryrun).

vmauth requires an auth configuration. Supply one with `WithAuthConfig` or `WithAuthConfigFile`, or build one with `WithUser`, `WithBearerToken` and `WithUnauthorizedUser`. These options copy the configuration to `/etc/vmauth/auth.yml` and set `-auth.config` to that path.

When the config has at least one user with a username or a token, vmauth delays every request with wrong or unknown credentials by 2 to 3 seconds. It then answers `401 Unauthorized`, or, with [WithUnauthorizedUser](#withunauthorizeduser), proxies the request like one without credentials. A request without credentials is never delayed.

To supply a different file directly, copy it with `testcontainers.WithFiles` and set `-auth.config` to its path. To explicitly reject all proxy requests, pass `vmauth.WithAuthConfig(strings.NewReader("{}"))`.

#### Image

The [startup example](#run-a-vmauth-container) uses `victoriametrics/vmauth:v1.158.0`.

### Container Options

#### WithAuthConfig

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithAuthConfig(r io.Reader)` uses the raw [auth config](https://docs.victoriametrics.com/victoriametrics/vmauth/#auth-config) read from `r`, for the features the typed options do not cover, such as routing by request path. vmauth replaces its `%{ENV_VAR}` placeholders with the environment variables of the container, e.g. from `testcontainers.WithEnv`; the typed options pass such placeholders as they are. The last `WithAuthConfig` or `WithAuthConfigFile` supplies the raw config. Use the typed options only when building the config from individual routes.

#### WithAuthConfigFile

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithAuthConfigFile(path string)` is `WithAuthConfig` for a file on the host.

#### WithUnauthorizedUser

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithUnauthorizedUser(urlPrefix ...string)` sets the backends for requests with missing or unrecognized credentials. Each call replaces the backend URLs for this route. The URLs follow the same rules as [WithUser](#withuser).

#### WithUser

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithUser(username, password string, urlPrefix ...string)` adds a user that authenticates with HTTP basic auth, e.g. `vmauth.WithUser("alice", "secret", "http://vmsingle:8428")`. Use it once per user. The username must not be empty; the password may be.

- A backend URL is an absolute `http` or `https` URL, and at least one is required. vmauth appends the request path to it, and load balances the requests among the URLs of the user.
- The option rejects credentials that vmauth would also accept for a user added before: the same `username:password` string, so `("a:b", "c")` conflicts with `("a", "b:c")`, or, with an empty password, a bearer token equal to the username.

#### WithBearerToken

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithBearerToken(token string, urlPrefix ...string)` adds a user that authenticates with the `Authorization: Bearer <token>` header. vmauth also accepts the token as a basic auth username with an empty password. Use it once per token. The token must not be empty; the backend URLs and the check for credentials added before are those of [WithUser](#withuser).

#### WithDryRun {: #vmauth-withdryrun }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDryRun()` makes vmauth check its auth configuration in a [dry run](#dry-runs).

#### WithResponseTimeout

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithResponseTimeout(d time.Duration)` sets the `-responseTimeout` flag: how long vmauth waits for the response of a backend. The upstream default is `5m`. A backend that does not answer in time is handled like one that is down: vmauth tries the other backends of the user, if any, and then answers with an error such as `502 Bad Gateway`. `d` must be positive.

#### WithRetryStatusCodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetryStatusCodes(codes ...int)` sets the `-retryStatusCodes` flag: the status codes of a backend response that make vmauth retry the request on the other backends of the user, e.g. `vmauth.WithRetryStatusCodes(http.StatusServiceUnavailable)`. By default vmauth retries only when a backend does not answer (see [load balancing](https://docs.victoriametrics.com/victoriametrics/vmauth/#load-balancing)). Each call replaces the previous list. A `retry_status_codes` field in the auth config takes precedence. At least one code is required, each between `100` and `599`.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of vmauth as reachable from the host, in the form `http://host:port`. By default vmauth serves its own endpoints, such as `/health`, `/metrics` and `/flags`, without authentication, so these paths of a backend cannot be reached through it. The `-httpInternalListenAddr` flag moves these endpoints to another address, and vmauth then proxies these paths too, including the `/health` request that `Run` waits for.

### Examples

#### Run a VMAuth container

This example starts vmauth with a basic auth user and a bearer token. vmauth starts although no backend runs: it connects to a backend only when it proxies a request.

<!--codeinclude-->
[Run a VMAuth container](../../modules/victoriastack/vmauth/examples_test.go) inside_block:runVMAuthContainer
<!--/codeinclude-->

#### Proxy to a VMSingle backend

This example starts VMSingle and vmauth on one network, and ingests a sample through vmauth without credentials, which gets `401 Unauthorized`, and with basic auth, which gets `204 No Content` from VictoriaMetrics.

<!--codeinclude-->
[Proxy to a VMSingle backend](../../modules/victoriastack/vmauth/examples_test.go) inside_block:proxyToVMSingle
<!--/codeinclude-->

## VMEstimator

The `vmestimator` package starts vmestimator, the VictoriaMetrics real-time cardinality estimator. vmestimator receives series over Prometheus remote write, usually from vmagent, estimates their cardinality in memory, and publishes the estimates as metrics on `/metrics`.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `8490/tcp`. `Run` waits until `/health` returns `200 OK`.

vmestimator requires a streams configuration (`-config`) or storage nodes (`-storageNode`). Use `WithConfig` or `WithConfigFile` to copy a streams file to `/etc/vmestimator/streams.yaml`. Use `WithStorageNodes` to run a selector.

vmestimator caches estimates for `30s` by default. For tests that read an estimate immediately after writing data, pass `testcontainers.WithCmdArgs("-cardinalityMetrics.cacheTTL=0")` and poll `/metrics`. vmestimator still caches the metrics page for one second.

#### Image

The [startup example](#run-a-vmestimator-container) uses `victoriametrics/vmestimator:v0.1.19`.

### Container Options

#### WithConfig

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithConfig(r io.Reader)` supplies the streams config read from `r`, in the [vmestimator format](https://docs.victoriametrics.com/victoriametrics/vmestimator/#configuration). The `interval` of a stream is how long it keeps the series it has seen, so use an interval longer than the test. An unknown field makes vmestimator exit at startup. The last `WithConfig` or `WithConfigFile` supplies the streams config. `WithStorageNodes` selects a different operating mode.

#### WithConfigFile

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithConfigFile(path string)` is `WithConfig` for a file on the host.

#### WithStorageNodes {: #vmestimator-withstoragenodes }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(urls ...string)` starts vmestimator in selector mode: it adds one `-storageNode` flag per URL and copies no streams config. The storage nodes are vmestimator containers with a streams config. Each time its metrics are read, a selector fetches their state and publishes their merged estimates: a series written to several storage nodes counts once. A URL is the base URL of a storage node, e.g. `http://vmestimator-storage-0:8490`; it must be an absolute `http` or `https` URL.

`Run` does not wait for the storage nodes: the `/health` endpoint of a selector ignores them. The estimates of a storage node that cannot be reached are missing from `/metrics`, and only the log of the selector says so. Start the storage nodes first.

#### WithDeduplicationInterval

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDeduplicationInterval(d time.Duration)` sets the `-deduplication.interval` flag: vmestimator drops the series it has already received during the interval before they reach the estimators, which saves CPU when the same series are written again and again. Zero, the upstream default, disables deduplication. `d` must be `0` or greater than `30s`: vmestimator exits at startup with a positive interval of `30s` or less.

- Keep the interval 3 to 5 times shorter than the shortest stream `interval`, or the estimate of a series that is still being written can drop.
- The interval is not a sliding window. vmestimator forgets each series once per interval, at a time that depends on the series, so two writes in a row can both pass: do not expect exact values of the `vmestimator_deduplication_passed_total` and `vmestimator_deduplication_dropped_total` metrics.
- By default the deduplication filters take up to 3% of the memory of the Docker host. Limit them with a flag such as `testcontainers.WithCmdArgs("-deduplication.maxSizeBytes=16MB")`.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vmestimator HTTP API as reachable from the host, in the form `http://host:port`.

#### RemoteWriteURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`RemoteWriteURL(ctx)` returns the URL of the Prometheus remote write endpoint as reachable from the host, in the form `http://host:port/api/v1/write`. vmestimator accepts only remote write v1 requests compressed with snappy or zstd, so send the data through [vmagent](#vmagent), e.g. with `vmagent.WithRemoteWriteURL("http://vmestimator:8490/api/v1/write")`. Start vmagent with the `-sortLabels` flag: vmestimator counts the same labels in another order as another series.

#### MetricsURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`MetricsURL(ctx)` returns the URL of the metrics page as reachable from the host, in the form `http://host:port/metrics`. The page has the estimates and the operational metrics of vmestimator. For two five-minute streams, one global and one grouped by `__name__`, 10 series named `http_requests_total` and 5 named `node_cpu` produce these estimates.

```text
cardinality_estimate{interval="5m0s",filter="",group_by_keys="__global__"} 15
cardinality_estimate{interval="5m0s",filter="",group_by_keys="__group__",group_by_values="__name__"} 2
cardinality_estimate{interval="5m0s",filter="",group_by_keys="__name__",group_by_values="http_requests_total",by__name__="http_requests_total"} 10
cardinality_estimate{interval="5m0s",filter="",group_by_keys="__name__",group_by_values="node_cpu",by__name__="node_cpu"} 5
```

A stream without `group_by` has one `__global__` line. A stream with `group_by` has one line per group, in no particular order, and a `__group__` line with the number of groups. Before any data arrives, only the `__global__` and `__group__` lines are there, with the value `0`: wait for the value you expect, not for a line.

### Examples

#### Run a VMEstimator container

This example starts vmestimator with an explicit streams config.

<!--codeinclude-->
[Run a VMEstimator container](../../modules/victoriastack/vmestimator/examples_test.go) inside_block:runVMEstimatorContainer
<!--/codeinclude-->

#### Estimate cardinality through vmagent

This example starts vmestimator with a stream that counts the series per job, and vmagent on the same network. It pushes three series of the job `api` and one of the job `db` to vmagent, polls the metrics page until both estimates appear, and prints the estimate lines.

<!--codeinclude-->
[Start vmestimator and vmagent](../../modules/victoriastack/vmestimator/examples_test.go) inside_block:runVMEstimatorWithVMAgent
[Push series and read the estimates](../../modules/victoriastack/vmestimator/examples_test.go) inside_block:cardinalityThroughVMAgent
[cardinalityEstimates helper](../../modules/victoriastack/vmestimator/examples_test.go) inside_block:cardinalityEstimatesHelper
<!--/codeinclude-->

#### Selector mode

This example configures a storage node with one five-minute stream and starts a selector for that node. The selector reports a global estimate of `0` before any data is written. The `cardinalityEstimates` helper is shown above.

<!--codeinclude-->
[Selector mode](../../modules/victoriastack/vmestimator/examples_test.go) inside_block:selectorMode
<!--/codeinclude-->

## VMAnomaly

The `vmanomaly` package starts an anomaly detection service that fits models to time series. Its [reader](https://docs.victoriametrics.com/anomaly-detection/components/reader/) can query metrics from VictoriaMetrics or derive numeric series from logs in VictoriaLogs or spans in VictoriaTraces using LogsQL `stats` queries. It writes anomaly scores as metrics to the configured output, such as VictoriaMetrics.

!!!warning
    Starting the vmanomaly service requires that the [VictoriaMetrics Enterprise Solution Agreement (ESA)](https://victoriametrics.com/legal/esa/) is accepted. Configuration validation with `WithDryRun()` requires no acceptance. The module never accepts the ESA for you: read it, then pass [WithAcceptEULA](#withaccepteula). vmanomaly verifies no license key.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `8490/tcp`. `Run` waits until `/health` returns `200 OK`.

Supply the configuration for the model you want to run and start its datasource first. To serve only the UI and API, pass `vmanomaly.WithConfig(strings.NewReader("preset: ui"))`. `/health` returns `200 OK` also when the datasource is unreachable: vmanomaly then keeps restarting its scheduler, which retries the connection with a backoff. To check that a model has run, query the writer's destination for `anomaly_score` (see [Fresh metrics](#fresh-metrics-victoriametrics)), or poll [MetricsURL](#vmanomaly-metricsurl) for `vmanomaly_model_runs_total{stage="infer"}`. The points of the first fit, at startup, get no score: write the points to score after `Run` returns.

vmanomaly takes config file paths as positional arguments. `WithConfig` and `WithConfigFile` supply `/etc/vmanomaly/config.yaml`. For a file already present in the image, pass its path directly.

vmanomaly merges all the config files on its command line. To add one, copy it with `testcontainers.WithFiles`, with `FileMode: 0o644` because vmanomaly does not run as root, and pass its path with `testcontainers.WithCmdArgs` before any flag that takes a value, such as `--loggerLevel=WARNING`: vmanomaly rejects a config path that follows such a flag.

A config that changes the `server` section needs matching options. For `port: 8491`, pass `testcontainers.WithExposedPorts("8491/tcp")` and `testcontainers.WithWaitStrategy(wait.ForHTTP("/health").WithPort("8491/tcp"))`, and build the URLs with `ctr.PortEndpoint(ctx, "8491/tcp", "http")`: [HTTPEndpoint](#vmanomaly-httpendpoint) and [MetricsURL](#vmanomaly-metricsurl) always use the port `8490`. A `path_prefix` goes before `/health` in the probe. A TLS certificate needs `WithTLS(true)` on the probe, with a `*tls.Config` for a self-signed certificate, and `"https"` in `PortEndpoint`.

#### Image

The [startup example](#run-a-vmanomaly-container) uses `victoriametrics/vmanomaly:v1.33.2`.

The image is large, about 245 MB compressed: allow time for its first pull.

### Container Options

#### WithAcceptEULA

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithAcceptEULA()` passes the `--eula` flag to vmanomaly. By using this option, you confirm that you have read the ESA and accept its terms.

`Run` also recognizes the other forms of acceptance that vmanomaly documents, passed with `testcontainers.WithCmdArgs` or `testcontainers.WithEnv`:

- `-eula`, `--eula=true` or `-eula=1`. The last occurrence wins, so `--eula=false` after `--eula` does not accept the ESA.
- A non-empty value of the deprecated `--license` or `--licenseFile` flag.
- A non-empty `VM_LICENSE_FILE` environment variable, unless the command sets `--licenseFile`, which overrides it.

#### WithDryRun {: #vmanomaly-withdryrun }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithDryRun()` passes `--dryRun` to validate the merged YAML configuration and exit. It requires no license or ESA acceptance. See [Dry runs](#dry-runs) for wait behavior.

#### WithConfig {: #vmanomaly-withconfig }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithConfig(r io.Reader)` supplies the config read from `r`, in the format of the [vmanomaly components](https://docs.victoriametrics.com/anomaly-detection/components/). The config is copied as is, so the `$VAR` and `$QUERY_KEY` placeholders of the writer `metric_format` reach vmanomaly unchanged. Supply a non-nil reader. The last `WithConfig` or `WithConfigFile` supplies the config.

#### WithConfigFile {: #vmanomaly-withconfigfile }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithConfigFile(path string)` is `WithConfig` for a file on the host.

### Container Methods

#### HTTPEndpoint {: #vmanomaly-httpendpoint }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vmanomaly HTTP server as reachable from the host, in the form `http://host:port`. It serves the UI at `/vmui/`, the API reference at `/docs` and the API, e.g. `/api/v1/server/buildinfo`.

#### MetricsURL {: #vmanomaly-metricsurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`MetricsURL(ctx)` returns the URL of the vmanomaly metrics page as reachable from the host, in the form `http://host:port/metrics`. It holds the metrics of the schedulers, models, reader and writer of the config, e.g. `vmanomaly_model_runs_total` and `vmanomaly_writer_datapoints_sent_total`.

### Examples

#### Run a VMAnomaly container

This example starts vmanomaly with the UI preset.

<!--codeinclude-->
[Run a VMAnomaly container](../../modules/victoriastack/vmanomaly/examples_test.go) inside_block:runVMAnomalyContainer
<!--/codeinclude-->

#### Detect anomalies in VMSingle data

This example backfills 10 minutes of data into VMSingle, starts vmanomaly with an online z-score model that reads and writes VMSingle, and sends a spike until an [instant query](#instant-query-helper) returns an anomaly score above 1.

<!--codeinclude-->
[Start VMSingle and vmanomaly](../../modules/victoriastack/vmanomaly/examples_test.go) inside_block:vmanomalyWithVMSingle
[vmanomaly config](../../modules/victoriastack/vmanomaly/examples_test.go) inside_block:vmanomalyConfig
[Wait for an anomaly](../../modules/victoriastack/vmanomaly/examples_test.go) inside_block:waitForAnomaly
[importPrometheus helper](../../modules/victoriastack/vmanomaly/examples_test.go) inside_block:importPrometheusHelper
<!--/codeinclude-->

## VLSingle

The `vlsingle` package starts single-node VictoriaLogs, a database for logs that is queried with LogsQL. It accepts logs as JSON lines and over the Elasticsearch bulk API, Loki, OpenTelemetry, Datadog, Splunk, journald and syslog.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `9428/tcp`. `Run` waits until `/health` returns `200 OK`. VictoriaLogs opens its storage before it starts serving HTTP, so the container is then ready for ingestion and querying.

The syslog listeners are off by default. To enable one, pass its flag and, to reach it from the host, expose its port, e.g. `testcontainers.WithCmdArgs("-syslog.listenAddr.tcp=:5140")` and `testcontainers.WithExposedPorts("5140/tcp")`.

#### Image

`vlsingle.Run(context.Background(), "victoriametrics/victoria-logs:v1.55.0")`

### Container Options

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `7d` and the minimum is one day: with a smaller value VictoriaLogs exits at startup.

!!!warning
    Logs with timestamps older than the retention period are dropped, while the ingestion request still succeeds. So are those more than two days in the future (`-futureRetention`). Give test logs timestamps inside the retention period.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag: VictoriaLogs forwards the requests that start with `/select/vmalert/` to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the VictoriaLogs HTTP API as reachable from the host, in the form `http://host:port`. It serves the ingestion APIs, e.g. `/insert/elasticsearch/_bulk` or `/insert/loki/api/v1/push`, as well as LogsQL queries at `/select/logsql/query` and the web UI at `/select/vmui/`.

A LogsQL query returns one JSON object per line, one for each matching log entry, in no guaranteed order: sort them in the query, e.g. with `| sort by (_time)`. When nothing matches, the response body is empty.

#### JSONLineURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`JSONLineURL(ctx)` returns the URL of the JSON lines ingestion endpoint as reachable from the host, in the form `http://host:port/insert/jsonline`. The `_msg_field`, `_time_field` and `_stream_fields` query arguments select the message, timestamp and log stream fields. See [Sending logs and spans](#sending-logs-and-spans).

#### ForceFlush {: #vlsingle-forceflush }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the logs ingested before the call searchable. One call is enough. See [Fresh logs](#fresh-logs-victorialogs).

### Examples

#### Run a VLSingle container

This example starts VictoriaLogs with a retention period of one day.

<!--codeinclude-->
[Run a VLSingle container](../../modules/victoriastack/vlsingle/examples_test.go) inside_block:runVLSingleContainer
<!--/codeinclude-->

#### Ingest, flush and query logs

This example sends two log entries as JSON lines with `app` as the log stream field, calls `ForceFlush` once, and reads the entries back with a LogsQL query sorted by time.

<!--codeinclude-->
[Ingest, flush and query logs](../../modules/victoriastack/vlsingle/examples_test.go) inside_block:vlsingleIngestAndQuery
<!--/codeinclude-->

## VLCluster

The `vlcluster` package starts a VictoriaLogs cluster: vlstorage nodes that store the logs, vlinsert nodes that accept them, and vlselect nodes that run LogsQL queries.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

Every node exposes the HTTP port `9428/tcp`, which also carries the traffic between the nodes. `Run` waits until `/health` of every node returns `200 OK`. vlselect answers `/health` before it can reach its storage nodes, so `Run` also waits until the LogsQL query `/select/logsql/query?query=*&limit=1` returns `200 OK` on every vlselect node. vlinsert has no such check: it contacts the storage nodes only when it has logs to send, and they are ready before it starts.

`Run` adds the `-select.disable` flag to the vlinsert nodes and the `-insert.disable` flag to the vlselect nodes, so each node serves only its own role.

#### Image

`vlcluster.Run(context.Background(), "victoriametrics/victoria-logs:v1.55.0")`

To run the nodes of one role with another image, pass `testcontainers.WithImage` in the customizers of that role.

### Cluster Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(n int)` sets the number of vlstorage nodes. VictoriaLogs has no replication: vlinsert spreads the logs across the storage nodes, and each log entry is stored on one of them. A storage node queried directly returns only the logs stored on it.

#### WithInsertNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithInsertNodes(n int)` sets the number of vlinsert nodes.

#### WithSelectNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithSelectNodes(n int)` sets the number of vlselect nodes.

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag of every vlstorage node, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `7d` and the minimum is one day: with a smaller value the storage nodes exit at startup.

!!!warning
    Logs with timestamps older than the retention period are dropped, while the ingestion request still succeeds. So are those more than two days in the future (`-futureRetention`). Give test logs timestamps inside the retention period.

#### WithVLStorageCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVLStorageCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vlstorage node, e.g. `vlcluster.WithVLStorageCustomizers(testcontainers.WithCmdArgs("-retention.maxDiskSpaceUsageBytes=1GiB"))`.

#### WithVLInsertCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVLInsertCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vlinsert node, e.g. `vlcluster.WithVLInsertCustomizers(testcontainers.WithCmdArgs("-insert.concurrency=4"))`.

#### WithVLSelectCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVLSelectCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vlselect node, e.g. `vlcluster.WithVLSelectCustomizers(testcontainers.WithCmdArgs("-search.maxQueryDuration=10s"))`.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag of every vlselect node: vlselect forwards the requests that start with `/select/vmalert/` to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Cluster Methods

#### InsertEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InsertEndpoint(ctx)` returns the base URL of the HTTP API of the first vlinsert node as reachable from the host, in the form `http://host:port`. Append the path of an ingestion API, e.g. `/insert/elasticsearch/_bulk`, `/insert/loki/api/v1/push`, `/insert/opentelemetry/v1/logs`, or `/insert/native`, which vlagent uses. For JSON lines, use [JSONLineURL](#vlcluster-jsonlineurl).

#### JSONLineURL {: #vlcluster-jsonlineurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`JSONLineURL(ctx)` returns the URL of the JSON lines ingestion endpoint of the first vlinsert node as reachable from the host, in the form `http://host:port/insert/jsonline`. The `_msg_field`, `_time_field` and `_stream_fields` query arguments select the message, timestamp and log stream fields. See [Sending logs and spans](#sending-logs-and-spans).

#### SelectEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`SelectEndpoint(ctx)` returns the base URL of the HTTP API of the first vlselect node as reachable from the host, in the form `http://host:port`. It serves LogsQL queries at `/select/logsql/query` and the web UI at `/select/vmui/`.

#### InternalInsertEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InternalInsertEndpoint()` returns `http://vlinsert:9428`, the URL of the shared alias of the vlinsert nodes, for containers attached to `Network()`, e.g. with `/insert/native` appended as the `-remoteWrite.url` of [vlagent](#vlagent).

#### InternalSelectEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InternalSelectEndpoint()` returns `http://vlselect:9428`, the URL of the shared alias of the vlselect nodes, for containers attached to `Network()`, e.g. as the URL of the VictoriaLogs datasource of a Grafana container.

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` flushes every vlinsert node, which sends the logs it buffers to the storage nodes and then flushes them. Call it together with the query in a retry loop: see [Fresh logs](#fresh-logs-victorialogs).

#### VLStorages, VLInserts, VLInsert, VLSelects and VLSelect

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`VLStorages()`, `VLInserts()` and `VLSelects()` return the containers of each role, in the order of their network aliases. `VLInsert()` and `VLSelect()` return the first node of their role, the one behind the host URL methods.

#### Network

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Network()` returns the Docker network of the cluster, to attach other containers to.

#### Terminate

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Terminate(ctx)` stops and removes the containers of the cluster, and then its network.

### Examples

#### Run a VictoriaLogs cluster

This example starts a cluster with two storage nodes, which keep the logs for one day.

<!--codeinclude-->
[Run a VictoriaLogs cluster](../../modules/victoriastack/vlcluster/examples_test.go) inside_block:runVLCluster
<!--/codeinclude-->

#### Insert and select

This example starts a cluster with two storage nodes, sends three log entries of two log streams to the JSON lines endpoint, and counts the entries of one stream through the select node, calling `ForceFlush` before each attempt until both entries of the stream appear.

<!--codeinclude-->
[Start a cluster](../../modules/victoriastack/vlcluster/examples_test.go) inside_block:runInsertAndSelectVLCluster
[Insert and select](../../modules/victoriastack/vlcluster/examples_test.go) inside_block:vlclusterInsertAndSelect
[postJSONLines helper](../../modules/victoriastack/vlcluster/examples_test.go) inside_block:postJSONLinesHelper
[countMatchingLogs helper](../../modules/victoriastack/vlcluster/examples_test.go) inside_block:countMatchingLogsHelper
<!--/codeinclude-->

## VLStorage

The `vlstorage` package starts a standalone vlstorage node, which stores the logs that [VLInsert](#vlinsert) nodes send to it and answers the queries of [VLSelect](#vlselect) nodes. See [Standalone cluster nodes](#standalone-cluster-nodes).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `9428/tcp`. `Run` waits until `/health` returns `200 OK`. VictoriaLogs opens its storage before it starts serving HTTP, so the node is then ready for ingestion and querying.

The vlinsert and vlselect nodes on the same network reach the node at its network alias and port `9428`, e.g. `vlinsert.WithStorageNodes("vlstorage-0:9428")`.

A node with a `-storageNode` flag, even with an empty value, does not store the logs it receives: it forwards them, and the queries, to the listed nodes. So `Run` returns an error, before it creates the container, if the final command sets `-storageNode`, or if the `storageNode` environment variable is set together with the `-envflag.enable` flag. Use [VLInsert](#vlinsert) and [VLSelect](#vlselect) for such nodes.

#### Image

`vlstorage.Run(context.Background(), "victoriametrics/victoria-logs:v1.55.0")`

### Container Options

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `7d` and the minimum is one day: with a smaller value VictoriaLogs exits at startup.

!!!warning
    Logs with timestamps older than the retention period are dropped, while the ingestion request still succeeds. So are those more than two days in the future (`-futureRetention`). Give test logs timestamps inside the retention period.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the HTTP API of the node as reachable from the host, in the form `http://host:port`. It serves the ingestion and query APIs of [VLSingle](#vlsingle), and a query sent to it returns only the logs stored on this node.

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the logs that have reached the node searchable. One call is enough for the logs sent to the node directly; for logs sent through an insert node, flush that node instead. See [Fresh logs](#fresh-logs-victorialogs).

### Examples

#### Run a VLStorage container

This example creates a network and starts a vlstorage node on it, with the network alias `vlstorage-0` and a retention period of one day.

<!--codeinclude-->
[Run a VLStorage container](../../modules/victoriastack/vlstorage/examples_test.go) inside_block:runVLStorage
<!--/codeinclude-->

## VLInsert

The `vlinsert` package starts a standalone vlinsert node, which accepts logs and spreads them across its storage nodes. Its main use is the [multi-level cluster setup](#multi-level-cluster-setup-victorialogs).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `9428/tcp`. `Run` waits until `/health` returns `200 OK`. `Run` does not wait for the storage nodes to be reachable: vlinsert buffers the logs and retries sending them.

vlinsert needs at least one storage node, see [Standalone cluster nodes](#standalone-cluster-nodes). A storage node is a vlstorage node at port `9428`, or a lower-level vlinsert node.

`Run` adds the `-select.disable` flag before the flags of the options, so the node only serves ingestion. Pass `testcontainers.WithCmdArgs("-select.disable=false")` to also serve queries; `testcontainers.WithCmd` removes the flag.

#### Image

The [startup example](#run-a-vlinsert-container) runs `victoriametrics/victoria-logs:v1.55.0` and the storage node on a shared Docker network so `vlinsert` can reach `vlstorage-0:9428`.

### Container Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(addrs ...string)` adds one `-storageNode` flag per address, e.g. `vlinsert.WithStorageNodes("vlstorage-0:9428")`.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vlinsert HTTP API as reachable from the host, in the form `http://host:port`. Append the path of an ingestion API, e.g. `/insert/elasticsearch/_bulk`, `/insert/loki/api/v1/push`, `/insert/opentelemetry/v1/logs`, or `/insert/native`, which vlagent uses. For JSON lines, use [JSONLineURL](#vlinsert-jsonlineurl).

#### JSONLineURL {: #vlinsert-jsonlineurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`JSONLineURL(ctx)` returns the URL of the JSON lines ingestion endpoint as reachable from the host, in the form `http://host:port/insert/jsonline`. The `_msg_field`, `_time_field` and `_stream_fields` query arguments select the message, timestamp and log stream fields. See [Sending logs and spans](#sending-logs-and-spans).

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the node send the logs it buffers to its storage nodes and then flush each of them. A lower-level vlinsert node passes the flush on, so in a multi-level cluster setup the flush of the top-level node reaches every storage node. Call it together with the query in a retry loop: see [Fresh logs](#fresh-logs-victorialogs).

### Multi-level cluster setup (VictoriaLogs)

In a [VictoriaLogs multi-level cluster setup](https://docs.victoriametrics.com/victorialogs/cluster/#multi-level-cluster-setup), the top-level vlinsert node lists the lower-level vlinsert nodes, e.g. `WithStorageNodes("az1-vlinsert:9428", "az2-vlinsert:9428")`, and the top-level vlselect node lists the lower-level vlselect nodes. In the example below, each lower-level cluster is a [VLStorage](#vlstorage) node, e.g. `az1-vlstorage:9428`, with a vlinsert node and a [VLSelect](#vlselect) node that list it.

The lower-level nodes need no extra flag: the `-select.disable` flag of a vlinsert node keeps the `/internal/insert` endpoint that the top-level vlinsert node uses, and the `-insert.disable` flag of a vlselect node keeps the `/internal/select/*` endpoints. So a top-level vlinsert node cannot list vlselect nodes, nor the other way round. Do not pass `-internalinsert.disable` to a lower-level vlinsert node, or `-internalselect.disable` to a lower-level vlselect node.

### Examples

#### Run a VLInsert container

This example starts a [VLStorage](#vlstorage) node and a vlinsert node that sends the logs to it, on a new network.

<!--codeinclude-->
[Run a VLInsert container](../../modules/victoriastack/vlinsert/examples_test.go) inside_block:runVLInsert
<!--/codeinclude-->

#### Multi-level cluster (VictoriaLogs)

This example starts two lower-level clusters, `az1` and `az2`, and a top-level vlinsert node and vlselect node that list their nodes. It sends one log entry for each of ten log streams to the top-level vlinsert node, then flushes that node and counts the logs through the top-level vlselect node in a retry loop. Last, it counts the logs of each lower-level cluster through its own vlselect node: both clusters hold a part of them.

<!--codeinclude-->
[Set up the clusters](../../modules/victoriastack/vlinsert/examples_test.go) inside_block:vlMultiLevelSetup
[Ingest and count](../../modules/victoriastack/vlinsert/examples_test.go) inside_block:vlMultiLevelIngestAndQuery
[postJSONLines helper](../../modules/victoriastack/vlinsert/examples_test.go) inside_block:postJSONLinesHelper
[countMatchingLogs helper](../../modules/victoriastack/vlinsert/examples_test.go) inside_block:countMatchingLogsHelper
<!--/codeinclude-->

## VLSelect

The `vlselect` package starts a standalone vlselect node, which sends LogsQL queries to its storage nodes and merges their results. Its main use is the [multi-level cluster setup](#multi-level-cluster-setup-victorialogs).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `9428/tcp`. `Run` waits until `/health` returns `200 OK`. vlselect answers `/health` before it can reach its storage nodes, so `Run` also waits until the LogsQL query `/select/logsql/query?query=*&limit=1` returns `200 OK`. The query fails while a storage node, or in a multi-level cluster setup a node below it, is unreachable; with the `-search.allowPartialResponse` flag, it succeeds as soon as one storage node is reachable.

vlselect needs at least one storage node, see [Standalone cluster nodes](#standalone-cluster-nodes). A storage node is a vlstorage node at port `9428`, or a lower-level vlselect node.

`Run` adds the `-insert.disable` flag before the flags of the options, so the node only serves queries. Pass `testcontainers.WithCmdArgs("-insert.disable=false")` to also accept logs; `testcontainers.WithCmd` removes the flag.

#### Image

The [startup example](#run-a-vlselect-container) runs `victoriametrics/victoria-logs:v1.55.0` and the storage node on a shared Docker network so `vlselect` can reach `vlstorage-0:9428`.

### Container Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(addrs ...string)` adds one `-storageNode` flag per address, e.g. `vlselect.WithStorageNodes("vlstorage-0:9428")`.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag: vlselect forwards the requests that start with `/select/vmalert/` to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vlselect HTTP API as reachable from the host, in the form `http://host:port`. It serves LogsQL queries at `/select/logsql/query` and the web UI at `/select/vmui/`.

### Examples

#### Run a VLSelect container

This example starts a [VLStorage](#vlstorage) node and a vlselect node that queries it, on a new network.

<!--codeinclude-->
[Run a VLSelect container](../../modules/victoriastack/vlselect/examples_test.go) inside_block:runVLSelect
<!--/codeinclude-->

#### Insert and select

This example starts a vlstorage node, and a vlinsert node and a vlselect node that list it, on a new network. It sends three log entries to the vlinsert node, then flushes that node and counts the two entries of the `shop` log stream through the vlselect node in a retry loop.

<!--codeinclude-->
[Set up the nodes](../../modules/victoriastack/vlselect/examples_test.go) inside_block:vlInsertAndSelectSetup
[Ingest and count](../../modules/victoriastack/vlselect/examples_test.go) inside_block:vlInsertAndSelectIngestAndQuery
[postJSONLines helper](../../modules/victoriastack/vlselect/examples_test.go) inside_block:postJSONLinesHelper
[countMatchingLogs helper](../../modules/victoriastack/vlselect/examples_test.go) inside_block:countMatchingLogsHelper
<!--/codeinclude-->

## VLAgent

The `vlagent` package starts vlagent, the VictoriaLogs agent, which accepts logs over the ingestion APIs of VictoriaLogs, and forwards them to one or more VictoriaLogs instances, such as [VLSingle](#vlsingle) or [VLCluster](#vlcluster). vlagent has no query API: read the logs back from the storage it forwards them to, see [Fresh logs](#fresh-logs-victorialogs).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `9429/tcp`. `Run` waits until `/health` returns `200 OK`. vlagent checks its flags before it starts serving HTTP, and exits if one of them is invalid, so once `/health` answers, vlagent is ready to accept logs.

`Run` does not wait for the remote write URLs to be reachable: vlagent buffers the logs and retries sending them. The delay between two attempts starts at one second and doubles after each failure, so start the storage before the agent.

vlagent needs at least one remote write URL: set it with [WithRemoteWriteURL](#vlagent-withremotewriteurl), with a `-remoteWrite.url` flag passed with `testcontainers.WithCmdArgs`, or with the `remoteWrite_url` environment variable when the `-envflag.enable` flag is set.

#### Image

Use `victoriametrics/vlagent:v1.55.0`. The [example](#forward-logs-to-vlsingle) starts the remote write target on the same Docker network and configures `vlagent` to reach it.

### Container Options

#### WithRemoteWriteURL {: #vlagent-withremotewriteurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRemoteWriteURL(urls ...string)` adds one `-remoteWrite.url` flag per URL, and vlagent sends all the logs to each of them. Each URL is the full URL of a native ingestion endpoint of VictoriaLogs, e.g. `http://vlsingle:9428/insert/native` for a VLSingle container with the network alias `vlsingle`, or `cluster.InternalInsertEndpoint() + "/insert/native"` for a VLCluster, unless a `-remoteWrite.format` flag selects another format for it. At least one URL must be given, and no URL may be empty.

The endpoint decides the [tenant](#tenants) of the logs:

- `/insert/native` stores all the logs in one tenant: the one of the `AccountID` and `ProjectID` headers set with the `-remoteWrite.headers` flag, e.g. `testcontainers.WithCmdArgs("-remoteWrite.headers=AccountID:1^^ProjectID:2")`, or `0:0` without them. The tenant headers that clients send to vlagent have no effect.
- `/insert/multitenant/native` keeps the tenant that each client sent to vlagent, and ignores the tenant headers of `-remoteWrite.headers`.

!!!warning
    If the storage rejects the logs with `400 Bad Request` or `404 Not Found`, e.g. because the path of the URL is wrong, vlagent drops the logs, while the request that brought them to vlagent has already succeeded. After any other error, vlagent keeps the logs and retries. Count the drops with the `vlagent_remotewrite_packets_dropped_total` metric.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vlagent HTTP API as reachable from the host, in the form `http://host:port`. It serves the ingestion APIs of VictoriaLogs, e.g. `/insert/elasticsearch/_bulk` or `/insert/loki/api/v1/push`, and the metrics of vlagent at `/metrics`. The ingestion APIs include the native endpoints of [WithRemoteWriteURL](#vlagent-withremotewriteurl), so one vlagent can forward to another.

#### JSONLineURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`JSONLineURL(ctx)` returns the URL of the JSON lines ingestion endpoint as reachable from the host, in the form `http://host:port/insert/jsonline`. The `_msg_field`, `_time_field` and `_stream_fields` query arguments select the message, timestamp and log stream fields. See [Sending logs and spans](#sending-logs-and-spans).

### Examples

#### Run a VLAgent container

This example starts vlagent with a remote write URL. Nothing listens at the URL, which does not keep vlagent from starting.

<!--codeinclude-->
[Run a VLAgent container](../../modules/victoriastack/vlagent/examples_test.go) inside_block:runVLAgentContainer
<!--/codeinclude-->

#### Forward logs to VLSingle

This example starts VLSingle and vlagent on one network, pushes a log entry to vlagent, and calls `ForceFlush` and a LogsQL query on VLSingle in a retry loop until the entry arrives.

<!--codeinclude-->
[Forward logs to VLSingle](../../modules/victoriastack/vlagent/examples_test.go) inside_block:vlagentToVLSingle
[postJSONLines helper](../../modules/victoriastack/vlagent/examples_test.go) inside_block:postJSONLinesHelper
[queryMessages helper](../../modules/victoriastack/vlagent/examples_test.go) inside_block:queryMessagesHelper
<!--/codeinclude-->

#### Forward logs to VLCluster

This example attaches vlagent to the network of a VLCluster with two storage nodes, stores two log entries in the tenant `1:2` with the `-remoteWrite.headers` flag, and calls `ForceFlush` and a LogsQL query through vlselect in this tenant in a retry loop until both entries arrive. The `postJSONLines` and `queryMessages` helpers are shown above.

<!--codeinclude-->
[Forward logs to VLCluster](../../modules/victoriastack/vlagent/examples_test.go) inside_block:vlagentToVLCluster
<!--/codeinclude-->

## VTSingle

The `vtsingle` package starts single-node VictoriaTraces, a database for traces. It accepts OpenTelemetry traces and is queried with the Jaeger and Tempo APIs and with LogsQL.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `10428/tcp`. `Run` waits until `/health` returns `200 OK`. VictoriaTraces opens its storage before it starts serving HTTP, so the container is then ready for ingestion and querying.

The OTLP gRPC listener is off by default. To enable it, pass its flag and, to reach it from the host, expose its port, e.g. `testcontainers.WithCmdArgs("-otlpGRPCListenAddr=:4317")` and `testcontainers.WithExposedPorts("4317/tcp")`.

#### Image

`vtsingle.Run(context.Background(), "victoriametrics/victoria-traces:v0.13.0")`

### Container Options

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `7d` and the minimum is one day: with a smaller value VictoriaTraces exits at startup.

!!!warning
    Spans with timestamps older than the retention period are dropped, while the ingestion request still succeeds. So are those more than two days in the future (`-futureRetention`). Give test spans timestamps inside the retention period.

#### WithLatencyOffset

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithLatencyOffset(d time.Duration)` sets the `-search.latencyOffset` flag: the Jaeger and Tempo searches and the LogsQL queries hide the spans whose timestamps are within the last `d`. The upstream default is `30s`, and with `0` the searches also return the most recent spans. `d` must not be negative.

#### WithIndexFlushInterval

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithIndexFlushInterval(d time.Duration)` sets the `-insert.indexFlushInterval` flag: how long, at most, a new trace ID waits before it is written to the trace ID index. The upstream default is `20s`; with `time.Second`, a flushed trace is found by its ID within a few seconds. `d` must be positive.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag: VictoriaTraces forwards the requests that start with `/select/vmalert/` to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the VictoriaTraces HTTP API as reachable from the host, in the form `http://host:port`. It serves the Jaeger API at `/select/jaeger`, the Tempo API at `/select/tempo`, LogsQL queries at `/select/logsql/query` and the web UI at `/select/vmui/`. For ingestion, use [OTLPTracesURL](#vtsingle-otlptracesurl).

In LogsQL every span is a log entry. A field name that contains `:` must be quoted in a filter, e.g. `"resource_attr:service.name":=checkout`: without the quotes, the filter matches nothing.

#### OTLPTracesURL {: #vtsingle-otlptracesurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`OTLPTracesURL(ctx)` returns the URL of the OpenTelemetry traces ingestion endpoint as reachable from the host, in the form `http://host:port/insert/opentelemetry/v1/traces`. See [Sending logs and spans](#sending-logs-and-spans).

#### ForceFlush {: #vtsingle-forceflush }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the spans ingested before the call searchable. One call is enough. The latency offset can still hide a flushed span from the searches, and a flushed trace cannot be looked up by its ID until it is in the trace ID index: see [Fresh traces](#fresh-traces-victoriatraces).

### Examples

#### Run a VTSingle container

This example starts VictoriaTraces with a retention period of one day.

<!--codeinclude-->
[Run a VTSingle container](../../modules/victoriastack/vtsingle/examples_test.go) inside_block:runVTSingleContainer
<!--/codeinclude-->

#### Look up a trace by its ID

This example starts VictoriaTraces with `WithLatencyOffset(0)` and `WithIndexFlushInterval(time.Second)`, sends a span in the OTLP/JSON format, and looks the trace up by its ID with the Jaeger API until it is found, with a `ForceFlush` before each attempt.

<!--codeinclude-->
[Look up a trace by its ID](../../modules/victoriastack/vtsingle/examples_test.go) inside_block:vtsingleIngestAndQuery
[sendSpan helper](../../modules/victoriastack/vtsingle/examples_test.go) inside_block:sendSpanHelper
[findTrace helper](../../modules/victoriastack/vtsingle/examples_test.go) inside_block:findTraceHelper
<!--/codeinclude-->

#### Query spans with LogsQL

This example starts VictoriaTraces with the upstream defaults, sends a span, calls `ForceFlush` once, and reads the span with a LogsQL query that filters on a quoted field name and passes `disable_latency_offset=1`. The `sendSpan` helper is shown above.

<!--codeinclude-->
[Query spans with LogsQL](../../modules/victoriastack/vtsingle/examples_test.go) inside_block:vtsingleLogsQL
<!--/codeinclude-->

## VTCluster

The `vtcluster` package starts a VictoriaTraces cluster: vtstorage nodes that store the spans, vtinsert nodes that accept OpenTelemetry traces, and vtselect nodes that serve the Jaeger, Tempo and LogsQL querying APIs.

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

Every node exposes the HTTP port `10428/tcp`, which also carries the traffic between the nodes. `Run` waits until `/health` of every node returns `200 OK`. vtselect answers `/health` before it can reach its storage nodes, so `Run` also waits until the LogsQL query `/select/logsql/query?query=*&limit=1` returns `200 OK` on every vtselect node. vtinsert has no such check: it contacts the storage nodes only when it has spans to send, and they are ready before it starts.

`Run` adds the `-select.disable` flag to the vtinsert nodes and the `-insert.disable` flag to the vtselect nodes, so each node serves only its own role.

#### Image

`vtcluster.Run(context.Background(), "victoriametrics/victoria-traces:v0.13.0")`

To run the nodes of one role with another image, pass `testcontainers.WithImage` in the customizers of that role.

### Cluster Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(n int)` sets the number of vtstorage nodes. VictoriaTraces has no replication: vtinsert sends all the spans of a trace to one storage node, chosen by the trace ID, so a storage node queried directly returns only the traces it holds.

#### WithInsertNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithInsertNodes(n int)` sets the number of vtinsert nodes.

#### WithSelectNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithSelectNodes(n int)` sets the number of vtselect nodes.

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag of every vtstorage node, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `7d` and the minimum is one day: with a smaller value the storage nodes exit at startup.

!!!warning
    Spans with timestamps older than the retention period are dropped, while the ingestion request still succeeds. So are those more than two days in the future (`-futureRetention`). Give test spans timestamps inside the retention period.

#### WithLatencyOffset {: #vtcluster-withlatencyoffset }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithLatencyOffset(d time.Duration)` sets the `-search.latencyOffset` flag of every vtselect node: the Jaeger and Tempo searches and the LogsQL queries hide the spans whose timestamps are within the last `d`. The upstream default is `30s`, and with `0` the searches also return the most recent spans. `d` must not be negative.

#### WithIndexFlushInterval {: #vtcluster-withindexflushinterval }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithIndexFlushInterval(d time.Duration)` sets the `-insert.indexFlushInterval` flag of every vtstorage node: how long, at most, a new trace ID waits before it is written to the trace ID index. The upstream default is `20s`; with `time.Second`, a flushed trace is found by its ID within a few seconds. `d` must be positive.

#### WithVTStorageCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVTStorageCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vtstorage node, e.g. `vtcluster.WithVTStorageCustomizers(testcontainers.WithCmdArgs("-retention.maxDiskSpaceUsageBytes=1GiB"))`.

#### WithVTInsertCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVTInsertCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vtinsert node, e.g. `vtcluster.WithVTInsertCustomizers(testcontainers.WithCmdArgs("-insert.concurrency=4"))`.

#### WithVTSelectCustomizers

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVTSelectCustomizers(customizers ...testcontainers.ContainerCustomizer)` applies the customizers to every vtselect node, e.g. `vtcluster.WithVTSelectCustomizers(testcontainers.WithCmdArgs("-search.maxQueryDuration=10s"))`.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag of every vtselect node: vtselect forwards the requests that start with `/select/vmalert/` to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Cluster Methods

#### InsertEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InsertEndpoint(ctx)` returns the base URL of the HTTP API of the first vtinsert node as reachable from the host, in the form `http://host:port`. For OpenTelemetry traces, use [OTLPTracesURL](#vtcluster-otlptracesurl).

#### OTLPTracesURL {: #vtcluster-otlptracesurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`OTLPTracesURL(ctx)` returns the URL of the OpenTelemetry traces ingestion endpoint of the first vtinsert node as reachable from the host, in the form `http://host:port/insert/opentelemetry/v1/traces`. See [Sending logs and spans](#sending-logs-and-spans).

#### SelectEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`SelectEndpoint(ctx)` returns the base URL of the HTTP API of the first vtselect node as reachable from the host, in the form `http://host:port`. It serves the Jaeger API at `/select/jaeger`, the Tempo API at `/select/tempo`, LogsQL queries at `/select/logsql/query` and the web UI at `/select/vmui/`.

#### InternalInsertEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InternalInsertEndpoint()` returns `http://vtinsert:10428`, the URL of the shared alias of the vtinsert nodes, for containers attached to `Network()`, e.g. with `/insert/opentelemetry/v1/traces` appended as the `-remoteWrite.url` of [vtagent](#vtagent).

#### InternalSelectEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`InternalSelectEndpoint()` returns `http://vtselect:10428`, the URL of the shared alias of the vtselect nodes, for containers attached to `Network()`, e.g. with `/select/jaeger` or `/select/tempo` appended as the URL of the Jaeger or Tempo datasource of a Grafana container.

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` flushes every vtinsert node, which sends the spans it buffers to the storage nodes and then flushes them. Call it together with the query in a retry loop: see [Fresh traces](#fresh-traces-victoriatraces).

#### VTStorages, VTInserts, VTInsert, VTSelects and VTSelect

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`VTStorages()`, `VTInserts()` and `VTSelects()` return the containers of each role, in the order of their network aliases. `VTInsert()` and `VTSelect()` return the first node of their role, the one behind the host URL methods.

#### Network

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Network()` returns the Docker network of the cluster, to attach other containers to.

#### Terminate

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Terminate(ctx)` stops and removes the containers of the cluster, and then its network.

### Examples

#### Run a VictoriaTraces cluster

This example starts a cluster with two storage nodes.

<!--codeinclude-->
[Run a VictoriaTraces cluster](../../modules/victoriastack/vtcluster/examples_test.go) inside_block:runVTCluster
<!--/codeinclude-->

#### Insert and look up a trace by ID

This example starts a cluster with two storage nodes, [WithLatencyOffset](#vtcluster-withlatencyoffset) set to `0` and [WithIndexFlushInterval](#vtcluster-withindexflushinterval) set to one second, sends a span to the OpenTelemetry traces endpoint in the OTLP/JSON format, and looks the trace up by its ID with the Jaeger API of the select node, calling `ForceFlush` before each attempt until the trace is found.

<!--codeinclude-->
[Start a cluster](../../modules/victoriastack/vtcluster/examples_test.go) inside_block:runInsertAndSelectVTCluster
[Insert and look up a trace by ID](../../modules/victoriastack/vtcluster/examples_test.go) inside_block:vtclusterInsertAndSelect
[sendSpan helper](../../modules/victoriastack/vtcluster/examples_test.go) inside_block:sendSpanHelper
[findTrace helper](../../modules/victoriastack/vtcluster/examples_test.go) inside_block:findTraceHelper
<!--/codeinclude-->

## VTStorage

The `vtstorage` package starts a standalone vtstorage node, which stores the spans that [VTInsert](#vtinsert) nodes send to it, builds the trace ID index and answers the queries of [VTSelect](#vtselect) nodes. See [Standalone cluster nodes](#standalone-cluster-nodes).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `10428/tcp`. `Run` waits until `/health` returns `200 OK`. VictoriaTraces opens its storage before it starts serving HTTP, so the node is then ready for ingestion and querying.

The vtinsert and vtselect nodes on the same network reach the node at its network alias and port `10428`, e.g. `vtinsert.WithStorageNodes("vtstorage-0:10428")`.

A node with a `-storageNode` flag, even with an empty value, does not store the spans it receives: it forwards them, and the queries, to the listed nodes. So `Run` returns an error, before it creates the container, if the final command sets `-storageNode`, or if the `storageNode` environment variable is set together with the `-envflag.enable` flag. Use [VTInsert](#vtinsert) and [VTSelect](#vtselect) for such nodes.

#### Image

`vtstorage.Run(context.Background(), "victoriametrics/victoria-traces:v0.13.0")`

### Container Options

#### WithRetentionPeriod

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRetentionPeriod(period string)` sets the `-retentionPeriod` flag, e.g. `"1d"`: a number with an optional suffix `s`, `h`, `d`, `w`, `M` or `y`, where no suffix means months. The upstream default is `7d` and the minimum is one day: with a smaller value VictoriaTraces exits at startup.

!!!warning
    Spans with timestamps older than the retention period are dropped, while the ingestion request still succeeds. So are those more than two days in the future (`-futureRetention`). Give test spans timestamps inside the retention period.

#### WithIndexFlushInterval

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithIndexFlushInterval(d time.Duration)` sets the `-insert.indexFlushInterval` flag: how long, at most, a new trace ID waits before it is written to the trace ID index. The upstream default is `20s`; with `time.Second`, a flushed trace is found by its ID within a few seconds. `d` must be positive.

The storage nodes build the index, also in a multi-level cluster setup, so set the flag on them: it has no effect on vtinsert and vtselect nodes.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the HTTP API of the node as reachable from the host, in the form `http://host:port`. It serves the ingestion and query APIs of [VTSingle](#vtsingle), and a query sent to it returns only the spans stored on this node.

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the spans that have reached the node searchable. One call is enough for the spans sent to the node directly; for spans sent through an insert node, flush that node instead. See [Fresh traces](#fresh-traces-victoriatraces).

### Examples

#### Run a VTStorage container

This example creates a network and starts a vtstorage node on it, with the network alias `vtstorage-0`, a retention period of one day and an index flush interval of one second.

<!--codeinclude-->
[Run a VTStorage container](../../modules/victoriastack/vtstorage/examples_test.go) inside_block:runVTStorage
<!--/codeinclude-->

## VTInsert

The `vtinsert` package starts a standalone vtinsert node, which accepts OpenTelemetry traces and spreads the spans across its storage nodes. Its main use is the [multi-level cluster setup](#multi-level-cluster-setup-victoriatraces).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `10428/tcp`. `Run` waits until `/health` returns `200 OK`. `Run` does not wait for the storage nodes to be reachable: vtinsert buffers the spans and retries sending them.

vtinsert needs at least one storage node, see [Standalone cluster nodes](#standalone-cluster-nodes). A storage node is a vtstorage node at port `10428`, or a lower-level vtinsert node.

`Run` adds the `-select.disable` flag before the flags of the options, so the node only serves ingestion. Pass `testcontainers.WithCmdArgs("-select.disable=false")` to also serve queries; `testcontainers.WithCmd` removes the flag.

#### Image

The [startup example](#run-a-vtinsert-container) runs `victoriametrics/victoria-traces:v0.13.0` and the storage node on a shared Docker network so `vtinsert` can reach `vtstorage-0:10428`.

### Container Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(addrs ...string)` adds one `-storageNode` flag per address, e.g. `vtinsert.WithStorageNodes("vtstorage-0:10428")`. vtinsert sends all the spans of a trace to the same node, chosen by the hash of the trace ID.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vtinsert HTTP API as reachable from the host, in the form `http://host:port`. For the OpenTelemetry traces endpoint, use [OTLPTracesURL](#vtinsert-otlptracesurl).

#### OTLPTracesURL {: #vtinsert-otlptracesurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`OTLPTracesURL(ctx)` returns the URL of the OpenTelemetry traces ingestion endpoint as reachable from the host, in the form `http://host:port/insert/opentelemetry/v1/traces`. See [Sending logs and spans](#sending-logs-and-spans).

#### ForceFlush

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ForceFlush(ctx)` makes the node send the spans it buffers to its storage nodes and then flush each of them. A lower-level vtinsert node passes the flush on, so in a multi-level cluster setup the flush of the top-level node reaches every storage node. Call it together with the query in a retry loop: see [Fresh traces](#fresh-traces-victoriatraces).

### Multi-level cluster setup (VictoriaTraces)

In a [VictoriaTraces multi-level cluster setup](https://docs.victoriametrics.com/victoriatraces/cluster/#multi-level-cluster-setup), the top-level vtinsert node lists the lower-level vtinsert nodes, e.g. `WithStorageNodes("az1-vtinsert:10428", "az2-vtinsert:10428")`, and the top-level vtselect node lists the lower-level vtselect nodes. In the example below, each lower-level cluster is a [VTStorage](#vtstorage) node, e.g. `az1-vtstorage:10428`, with a vtinsert node and a [VTSelect](#vtselect) node that list it.

- The lower-level nodes need no extra flag: the `-select.disable` flag of a vtinsert node keeps the `/internal/insert` endpoint that the top-level vtinsert node uses, and the `-insert.disable` flag of a vtselect node keeps the `/internal/select/*` endpoints. So a top-level vtinsert node cannot list vtselect nodes, nor the other way round. Do not pass `-internalinsert.disable` to a lower-level vtinsert node, or `-internalselect.disable` to a lower-level vtselect node.
- To read fresh spans, flush the top-level vtinsert node, set `WithLatencyOffset` on the top-level vtselect node, and set `WithIndexFlushInterval` on the vtstorage nodes, which write the trace ID index.

### Examples

#### Run a VTInsert container

This example starts a [VTStorage](#vtstorage) node and a vtinsert node that sends the spans to it, on a new network.

<!--codeinclude-->
[Run a VTInsert container](../../modules/victoriastack/vtinsert/examples_test.go) inside_block:runVTInsert
<!--/codeinclude-->

#### Multi-level cluster (VictoriaTraces)

This example starts two lower-level clusters, `az1` and `az2`, and a top-level vtinsert node and vtselect node that list their nodes, with `WithLatencyOffset(0)` on every vtselect node. It sends ten traces of one span each to the top-level vtinsert node, then flushes that node and counts the spans through the top-level vtselect node in a retry loop. Last, it counts the spans of each lower-level cluster through its own vtselect node: both clusters hold a part of them.

<!--codeinclude-->
[Set up the clusters](../../modules/victoriastack/vtinsert/examples_test.go) inside_block:vtMultiLevelSetup
[Ingest and count](../../modules/victoriastack/vtinsert/examples_test.go) inside_block:vtMultiLevelIngestAndQuery
[sendSpan helper](../../modules/victoriastack/vtinsert/examples_test.go) inside_block:sendSpanHelper
[countSpans helper](../../modules/victoriastack/vtinsert/examples_test.go) inside_block:countSpansHelper
<!--/codeinclude-->

## VTSelect

The `vtselect` package starts a standalone vtselect node, which sends the Jaeger, Tempo and LogsQL queries to its storage nodes and merges their results. Its main use is the [multi-level cluster setup](#multi-level-cluster-setup-victoriatraces).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `10428/tcp`. `Run` waits until `/health` returns `200 OK`. vtselect answers `/health` before it can reach its storage nodes, so `Run` also waits until the LogsQL query `/select/logsql/query?query=*&limit=1` returns `200 OK`. The query fails while a storage node, or in a multi-level cluster setup a node below it, is unreachable; with the `-search.allowPartialResponse` flag, it succeeds as soon as one storage node is reachable.

vtselect needs at least one storage node, see [Standalone cluster nodes](#standalone-cluster-nodes). A storage node is a vtstorage node at port `10428`, or a lower-level vtselect node.

`Run` adds the `-insert.disable` flag before the flags of the options, so the node only serves queries. Pass `testcontainers.WithCmdArgs("-insert.disable=false")` to also accept spans; `testcontainers.WithCmd` removes the flag.

#### Image

The [startup example](#run-a-vtselect-container) runs `victoriametrics/victoria-traces:v0.13.0` and the storage node on a shared Docker network so `vtselect` can reach `vtstorage-0:10428`.

### Container Options

#### WithStorageNodes

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithStorageNodes(addrs ...string)` adds one `-storageNode` flag per address, e.g. `vtselect.WithStorageNodes("vtstorage-0:10428")`.

#### WithLatencyOffset

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithLatencyOffset(d time.Duration)` sets the `-search.latencyOffset` flag: the Jaeger and Tempo searches and the LogsQL queries hide the spans whose timestamps are within the last `d`. The upstream default is `30s`, and with `0` the searches also return the most recent spans. `d` must not be negative. The node that receives the query from the client applies its own offset, so in a multi-level cluster setup set it on the top-level vtselect node.

#### WithVMAlertProxyURL

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithVMAlertProxyURL(rawURL string)` sets the `-vmalert.proxyURL` flag: vtselect forwards the requests that start with `/select/vmalert/` to vmalert at this URL. See [vmalert proxy](#vmalert-proxy).

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vtselect HTTP API as reachable from the host, in the form `http://host:port`. It serves the Jaeger API at `/select/jaeger`, the Tempo API at `/select/tempo`, LogsQL queries at `/select/logsql/query` and the web UI at `/select/vmui/`.

### Examples

#### Run a VTSelect container

This example starts a [VTStorage](#vtstorage) node and a vtselect node that queries it, with `WithLatencyOffset(0)`, on a new network.

<!--codeinclude-->
[Run a VTSelect container](../../modules/victoriastack/vtselect/examples_test.go) inside_block:runVTSelect
<!--/codeinclude-->

#### Insert and look up a trace by ID

This example starts a vtstorage node with `WithIndexFlushInterval(time.Second)`, and a vtinsert node and a vtselect node that list it, on a new network. It sends a span to the vtinsert node, then flushes that node and looks the trace up by its ID with the Jaeger API of the vtselect node in a retry loop.

<!--codeinclude-->
[Set up the nodes](../../modules/victoriastack/vtselect/examples_test.go) inside_block:vtInsertAndSelectSetup
[Ingest and look up](../../modules/victoriastack/vtselect/examples_test.go) inside_block:vtInsertAndSelectIngestAndQuery
[sendSpan helper](../../modules/victoriastack/vtselect/examples_test.go) inside_block:sendSpanHelper
[findTrace helper](../../modules/victoriastack/vtselect/examples_test.go) inside_block:findTraceHelper
<!--/codeinclude-->

## VTAgent

The `vtagent` package starts vtagent, the VictoriaTraces agent, which accepts OpenTelemetry spans over OTLP/HTTP, and forwards them to one or more VictoriaTraces instances, such as [VTSingle](#vtsingle) or [VTCluster](#vtcluster). vtagent has no query API: read the spans back from the storage it forwards them to, see [Fresh traces](#fresh-traces-victoriatraces).

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The container exposes the HTTP port `10429/tcp`. `Run` waits until `/health` returns `200 OK`. vtagent checks its flags before it starts serving HTTP, and exits if one of them is invalid, so once `/health` answers, vtagent is ready to accept spans.

The OTLP gRPC listener is off by default. To enable it, pass its flag and, to reach it from the host, expose its port, e.g. `testcontainers.WithCmdArgs("-otlpGRPCListenAddr=:4317")` and `testcontainers.WithExposedPorts("4317/tcp")`.

`Run` does not wait for the remote write URLs to be reachable: vtagent buffers the spans and retries sending them. The delay between two attempts starts at one second and doubles after each failure, so start the storage before the agent.

vtagent needs at least one remote write URL: set it with [WithRemoteWriteURL](#vtagent-withremotewriteurl), with a `-remoteWrite.url` flag passed with `testcontainers.WithCmdArgs`, or with the `remoteWrite_url` environment variable when the `-envflag.enable` flag is set.

#### Image

Use `victoriametrics/vtagent:v0.13.0`. The [example](#forward-traces-to-vtsingle) starts the remote write target on the same Docker network and configures `vtagent` to reach it.

### Container Options

#### WithRemoteWriteURL {: #vtagent-withremotewriteurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`WithRemoteWriteURL(urls ...string)` adds one `-remoteWrite.url` flag per URL, and vtagent sends all the spans to each of them. Each URL is the full URL of an OTLP/HTTP traces ingestion endpoint, which for VictoriaTraces ends with `/insert/opentelemetry/v1/traces`: e.g. `http://vtsingle:10428/insert/opentelemetry/v1/traces` for a VTSingle container with the network alias `vtsingle`, or `cluster.InternalInsertEndpoint() + "/insert/opentelemetry/v1/traces"` for a VTCluster. At least one URL must be given, and no URL may be empty.

VictoriaTraces stores all the spans in one [tenant](#tenants): the one of the `AccountID` and `ProjectID` headers set with the `-remoteWrite.headers` flag, e.g. `testcontainers.WithCmdArgs("-remoteWrite.headers=AccountID:1^^ProjectID:2")`, or `0:0` without them. The tenant headers that clients send to vtagent have no effect.

!!!warning
    If the storage rejects the spans with `400 Bad Request` or `404 Not Found`, e.g. because the path of the URL is wrong, vtagent drops the spans, while the request that brought them to vtagent has already succeeded. After any other error, vtagent keeps the spans and retries. Count the drops with the `vtagent_remotewrite_packets_dropped_total` metric.

### Container Methods

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the base URL of the vtagent HTTP API as reachable from the host, in the form `http://host:port`. It serves the ingestion endpoint of [OTLPTracesURL](#vtagent-otlptracesurl), and the metrics of vtagent at `/metrics`.

#### OTLPTracesURL {: #vtagent-otlptracesurl }

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`OTLPTracesURL(ctx)` returns the URL of the OpenTelemetry traces ingestion endpoint as reachable from the host, in the form `http://host:port/insert/opentelemetry/v1/traces`. See [Sending logs and spans](#sending-logs-and-spans).

### Examples

#### Run a VTAgent container

This example starts vtagent with a remote write URL. Nothing listens at the URL, which does not keep vtagent from starting.

<!--codeinclude-->
[Run a VTAgent container](../../modules/victoriastack/vtagent/examples_test.go) inside_block:runVTAgentContainer
<!--/codeinclude-->

#### Forward traces to VTSingle

This example starts VTSingle with `WithIndexFlushInterval(time.Second)` and vtagent on one network, sends a span to vtagent, and calls `ForceFlush` and a lookup of the trace by its ID with the Jaeger API in a retry loop until the trace is found.

<!--codeinclude-->
[Forward traces to VTSingle](../../modules/victoriastack/vtagent/examples_test.go) inside_block:vtagentToVTSingle
[sendSpan helper](../../modules/victoriastack/vtagent/examples_test.go) inside_block:sendSpanHelper
[findTrace helper](../../modules/victoriastack/vtagent/examples_test.go) inside_block:findTraceHelper
<!--/codeinclude-->

#### Forward traces to VTCluster

This example attaches vtagent to the network of a VTCluster with two storage nodes and `WithIndexFlushInterval(time.Second)`, sends a span to vtagent, and calls `ForceFlush` and a lookup of the trace by its ID through vtselect in a retry loop until the trace is found. The `sendSpan` and `findTrace` helpers are shown above.

<!--codeinclude-->
[Forward traces to VTCluster](../../modules/victoriastack/vtagent/examples_test.go) inside_block:vtagentToVTCluster
<!--/codeinclude-->
