package vmnode_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
)

func TestTenantPath(t *testing.T) {
	require.Equal(t, "/prometheus", vmnode.TenantPath(""))
	require.Equal(t, "/0/prometheus", vmnode.TenantPath("0"))
	require.Equal(t, "/1:2/prometheus", vmnode.TenantPath("1:2"))
	require.Equal(t, "/multitenant/prometheus", vmnode.TenantPath("multitenant"))
}

func TestStorageNodesReachable(t *testing.T) {
	const (
		reachableA      = `vm_rpc_vmstorage_is_reachable{name="vminsert", addr="a:8400", rpc_call="metric_rows"} 1`
		reachableB      = `vm_rpc_vmstorage_is_reachable{name="vminsert", addr="b:8400", rpc_call="metric_rows"} 1`
		unreachableB    = `vm_rpc_vmstorage_is_reachable{name="vminsert", addr="b:8400", rpc_call="metric_rows"} 0`
		legacyReachable = `vm_rpc_vmstorage_is_reachable{name="vminsert", addr="a:8400"} 1`
		legacyRead      = `vm_tcpdialer_read_bytes_total{name="vminsert", addr="a:8400"} 5`
		readA           = `vm_tcpdialer_read_bytes_total{name="vminsert_metric_rows", addr="a:8400"} 5`
		readB           = `vm_tcpdialer_read_bytes_total{name="vminsert_metric_rows", addr="b:8400"} 5`
		notReadA        = `vm_tcpdialer_read_bytes_total{name="vminsert_metric_rows", addr="a:8400"} 0`
		notReadB        = `vm_tcpdialer_read_bytes_total{name="vminsert_metric_rows", addr="b:8400"} 0`
		connsA          = `vm_tcpdialer_conns{name="vminsert_metric_rows", addr="a:8400"} 1`
		metadataA       = `vm_tcpdialer_read_bytes_total{name="vminsert_metricmetadata_rows", addr="a:8400"} 5`
		other           = `vm_rpc_vmstorage_is_read_only{name="vminsert", addr="a:8400", rpc_call="metric_rows"} 0`
		comment         = `# HELP vm_rpc_vmstorage_is_reachable whatever`
		noLabels        = `vm_app_uptime_seconds 12`
	)

	tests := []struct {
		name string
		page []string
		want bool
	}{
		{name: "metric-missing", page: []string{other, readA}},
		{name: "pre-v1.130-dialer", page: []string{legacyReachable, legacyRead}, want: true},
		{name: "one-connected", page: []string{comment, noLabels, other, reachableA, readA}, want: true},
		// At startup vminsert reports every node as reachable before
		// dialing it.
		{name: "not-dialed-yet", page: []string{reachableA, reachableB, notReadA, notReadB}},
		// A paused node accepts the TCP connection but never completes
		// the handshake.
		{name: "handshake-pending", page: []string{reachableA, connsA, notReadA}},
		{name: "one-not-read-yet", page: []string{reachableA, reachableB, readA, notReadB}},
		{name: "all-connected", page: []string{reachableA, reachableB, readA, readB}, want: true},
		{name: "one-unreachable", page: []string{reachableA, unreachableB, readA}},
		{name: "read-from-different-address", page: []string{reachableA, readB}},
		// The metadata connection may complete its handshake before the one
		// that carries the rows: only the latter counts.
		{name: "only-metadata-read", page: []string{reachableA, notReadA, metadataA}},
		{name: "rows-and-metadata-read", page: []string{reachableA, metadataA, readA}, want: true},
	}

	strategy := vmnode.StorageNodesReachableWait("8480/tcp")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := strings.NewReader(strings.Join(tt.page, "\n") + "\n")
			require.Equal(t, tt.want, strategy.ResponseMatcher(body))
		})
	}
}

func TestCompleteLabelsWait(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "complete", body: `{"status":"success","isPartial":false,"data":[]}`, want: true},
		{name: "no-is-partial", body: `{"status":"success","data":[]}`, want: true},
		{name: "partial", body: `{"status":"success","isPartial":true,"data":[]}`},
		{name: "error", body: `{"status":"error","error":"cannot fetch labels"}`},
		{name: "invalid-json", body: `not json`},
	}

	strategy := vmnode.CompleteLabelsWait("8481/tcp")
	require.Equal(t, "/select/0/prometheus/api/v1/labels", strategy.Path)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, strategy.ResponseMatcher(strings.NewReader(tt.body)))
		})
	}
}

type flushTarget struct {
	testcontainers.Container
	endpoint string
}

func (f flushTarget) PortEndpoint(context.Context, string, string) (string, error) {
	return f.endpoint, nil
}

func TestForceFlush(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr string
	}{
		{name: "ok", status: http.StatusOK},
		{name: "unexpected-status", status: http.StatusServiceUnavailable, wantErr: "unexpected status code 503: server message"},
		{name: "redirect", status: http.StatusFound, wantErr: "unexpected status code 302: server message"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.RequestURI != "/internal/force_flush" || r.ContentLength != 0 {
					t.Errorf("unexpected flush request: %s %s, content length %d", r.Method, r.RequestURI, r.ContentLength)
				}
				if tt.status == http.StatusFound {
					w.Header().Set("Location", "/elsewhere")
				}
				w.WriteHeader(tt.status)
				fmt.Fprint(w, "server message")
			}))
			t.Cleanup(srv.Close)
			err := vmnode.ForceFlush(t.Context(), flushTarget{endpoint: srv.URL}, "8482/tcp")
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestLogsQLProbeWait(t *testing.T) {
	probe := vmnode.LogsQLProbeWait("9428/tcp")
	require.Equal(t, "/select/logsql/query?query=*&limit=1", probe.Path)
	require.Equal(t, "9428/tcp", fmt.Sprint(probe.Port))
}
