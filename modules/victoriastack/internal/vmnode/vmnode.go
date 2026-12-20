// Package vmnode provides readiness probes and the "/internal/force_flush"
// request for VictoriaMetrics, VictoriaLogs and VictoriaTraces nodes. It
// also builds tenant paths for the VictoriaMetrics insert and select APIs.
package vmnode

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// metricRowsDialer is the "name" label of the vminsert dialer metrics of
	// the connections that carry the ingested rows to the storage nodes.
	metricRowsDialer = "vminsert_metric_rows"

	// maxErrorBodySize limits how much of an error response body is included
	// in the returned errors.
	maxErrorBodySize = 4 << 10
)

// TenantPath returns the path of the Prometheus API of the given tenant below
// the "/insert" or "/select" prefix: "/<tenant>/prometheus", or
// "/prometheus" when tenant is empty.
func TenantPath(tenant string) string {
	if tenant == "" {
		return "/prometheus"
	}

	return "/" + tenant + "/prometheus"
}

// HealthWait returns a wait strategy that waits until the "/health" endpoint
// on port returns 200. All the VictoriaMetrics, VictoriaLogs and
// VictoriaTraces components serve it without authentication.
func HealthWait(port string) vmopt.LastLogLineWait {
	return vmopt.LastLogLineWait{Strategy: wait.ForHTTP("/health").WithPort(port).WithStatusCodeMatcher(isStatusOK)}
}

// LogsQLProbeWait returns a wait strategy for a VictoriaLogs or
// VictoriaTraces select node on port: it waits until a LogsQL query returns
// 200. The query fails with 502 while any storage node of the select node
// is unreachable, so the probe passes once the node can answer queries.
func LogsQLProbeWait(port string) *wait.HTTPStrategy {
	return wait.ForHTTP("/select/logsql/query?query=*&limit=1").WithPort(port).WithStatusCodeMatcher(isStatusOK)
}

// isStatusOK reports whether status is 200 OK.
func isStatusOK(status int) bool {
	return status == http.StatusOK
}

// StorageNodesReachableWait returns a wait strategy for the "/metrics" page
// of vminsert on port. It waits for a connection to every storage node
// reported by the running vminsert, including when reusing a named container.
func StorageNodesReachableWait(port string) *wait.HTTPStrategy {
	return wait.ForHTTP("/metrics").
		WithPort(port).
		WithStatusCodeMatcher(isStatusOK).
		WithResponseMatcher(storageNodesReachable)
}

// vminsert registers a reachability gauge for every storage node before
// serving /metrics. Each gauge starts at 1, even before the first dial.
// Bytes read by the metric rows dialer confirm the storage RPC handshake.
// The metadata dialer has a separate connection and can finish first.
func storageNodesReachable(body io.Reader) bool {
	reachable := make(map[string]bool)
	readBytes := make(map[string]bool)
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		name, labels, value, ok := parseMetricLine(scanner.Text())
		if !ok {
			continue
		}

		addr, ok := labelValue(labels, "addr")
		if !ok {
			continue
		}

		switch name {
		case "vm_rpc_vmstorage_is_reachable":
			if value != 1 {
				return false
			}

			reachable[addr] = true
		case "vm_tcpdialer_read_bytes_total":
			dialer, _ := labelValue(labels, "name")
			if (dialer == metricRowsDialer || dialer == "vminsert") && value > 0 {
				readBytes[addr] = true
			}
		}
	}

	if scanner.Err() != nil || len(reachable) == 0 {
		return false
	}

	for addr := range reachable {
		if !readBytes[addr] {
			return false
		}
	}
	return true
}

// parseMetricLine parses a line of the Prometheus text exposition format,
// e.g. `name{addr="a:8400", rpc_call="metric_rows"} 1`, returning the metric
// name, its labels (see [labelValue]) and its value. ok is false for
// comments, lines without labels and lines that cannot be parsed.
func parseMetricLine(line string) (name, labels string, value float64, ok bool) {
	name, rest, found := strings.Cut(line, "{")
	if !found {
		return "", "", 0, false
	}

	labels, valueStr, found := strings.Cut(rest, "} ")
	if !found {
		return "", "", 0, false
	}

	value, err := strconv.ParseFloat(strings.TrimSpace(valueStr), 64)
	if err != nil {
		return "", "", 0, false
	}

	return name, labels, value, true
}

// labelValue returns the unquoted value of the label key in labels, the
// comma-separated `key="value"` pairs of a metric line.
func labelValue(labels, key string) (string, bool) {
	for labels != "" {
		labels = strings.TrimLeft(labels, ", ")
		k, rest, found := strings.Cut(labels, "=")
		if !found {
			return "", false
		}

		quoted, err := strconv.QuotedPrefix(rest)
		if err != nil {
			return "", false
		}

		if k == key {
			v, err := strconv.Unquote(quoted)
			return v, err == nil
		}

		labels = rest[len(quoted):]
	}

	return "", false
}

// CompleteLabelsWait returns a wait strategy satisfied once the vmselect
// labels API on port returns a successful, non-partial response, which
// happens once vmselect can reach its storage nodes. With
// -replicationFactor=rf, up to rf-1 unreachable nodes still give a complete
// response.
func CompleteLabelsWait(port string) *wait.HTTPStrategy {
	return wait.ForHTTP("/select/0/prometheus/api/v1/labels").
		WithPort(port).
		WithStatusCodeMatcher(isStatusOK).
		WithResponseMatcher(isCompleteResponse)
}

// isCompleteResponse reports whether body is a successful, non-partial
// response of the VictoriaMetrics querying API.
func isCompleteResponse(body io.Reader) bool {
	var resp struct {
		Status    string `json:"status"`
		IsPartial bool   `json:"isPartial"`
	}
	if err := json.NewDecoder(body).Decode(&resp); err != nil {
		return false
	}

	return resp.Status == "success" && !resp.IsPartial
}

// ForceFlush sends a POST request to the node's "/internal/force_flush" endpoint.
// It returns an error for any response other than 200 OK.
func ForceFlush(ctx context.Context, ctr testcontainers.Container, port string) error {
	endpoint, err := ctr.PortEndpoint(ctx, port, "http")
	if err != nil {
		return fmt.Errorf("http endpoint: %w", err)
	}
	body, err := Request(ctx, http.MethodPost, endpoint+"/internal/force_flush")
	if err != nil {
		return err
	}
	defer body.Close()

	_, _ = io.Copy(io.Discard, body)
	return nil
}

// Request sends an HTTP request to a component endpoint and returns its body on
// HTTP 200. The caller must close the body.
func Request(ctx context.Context, method, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}

	resp, err := componentClient.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySize))
		return nil, fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, body)
	}

	return resp.Body, nil
}

// Preserve the endpoint's own status, including redirects.
var componentClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}
