// Package victoriastack provides Testcontainers support for VictoriaMetrics,
// VictoriaLogs, VictoriaTraces and their companion components.
//
// Each component has its own subpackage with a Run function that starts it.
//
// VictoriaMetrics:
//   - vmsingle: single-node VictoriaMetrics
//   - vmcluster: a VictoriaMetrics cluster of vmstorage, vminsert and vmselect
//     nodes on its own Docker network
//   - vmstorage: a standalone vmstorage node, which stores the data
//   - vminsert: a standalone vminsert node, which accepts the ingested data
//     and spreads it across its storage nodes
//   - vmselect: a standalone vmselect node, which runs the queries against
//     its storage nodes
//   - vmagent: the agent that scrapes and receives metrics and forwards them
//     to remote storage
//   - vmestimator: estimates metric cardinality in real time
//
// VictoriaLogs:
//   - vlsingle: single-node VictoriaLogs
//   - vlcluster: a VictoriaLogs cluster of vlstorage, vlinsert and vlselect
//     nodes on its own Docker network
//   - vlstorage: a standalone vlstorage node, which stores the logs
//   - vlinsert: a standalone vlinsert node, which accepts the ingested logs
//     and spreads them across its storage nodes
//   - vlselect: a standalone vlselect node, which runs the queries against
//     its storage nodes
//   - vlagent: the agent that receives logs and forwards them to VictoriaLogs
//
// VictoriaTraces:
//   - vtsingle: single-node VictoriaTraces
//   - vtcluster: a VictoriaTraces cluster of vtstorage, vtinsert and vtselect
//     nodes on its own Docker network
//   - vtstorage: a standalone vtstorage node, which stores the spans
//   - vtinsert: a standalone vtinsert node, which accepts the ingested spans
//     and spreads them across its storage nodes
//   - vtselect: a standalone vtselect node, which runs the queries against
//     its storage nodes
//   - vtagent: the agent that receives OpenTelemetry traces and forwards them
//     to VictoriaTraces
//
// Shared across VictoriaMetrics, VictoriaLogs and VictoriaTraces:
//   - vmauth: an HTTP proxy for authentication, routing and load balancing
//   - vmalert: evaluates alerting and recording rules against metrics, logs
//     or trace spans
//   - alertmanager: Prometheus Alertmanager, which receives alerts from
//     vmalert and routes notifications
//   - vmanomaly: detects anomalies in time series queried from VictoriaMetrics
//     or derived from logs and spans with LogsQL. Running the service requires acceptance of
//     the VictoriaMetrics Enterprise Solution Agreement. A dry run validates
//     the configuration without accepting the agreement.
//
// The packages of the standalone storage, insert and select nodes are meant
// for custom topologies, such as a multi-level cluster setup. For a regular
// cluster, the cluster package of the product starts and wires all the nodes.
package victoriastack
