package vmtest_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

func TestNewIDs(t *testing.T) {
	traceID, otherTraceID := vmtest.NewTraceID(), vmtest.NewTraceID()
	require.Regexp(t, `^[0-9a-f]{32}$`, traceID)
	require.NotEqual(t, traceID, otherTraceID)

	spanID, otherSpanID := vmtest.NewSpanID(), vmtest.NewSpanID()
	require.Regexp(t, `^[0-9a-f]{16}$`, spanID)
	require.NotEqual(t, spanID, otherSpanID)
}

func TestOTLPTraces(t *testing.T) {
	end := time.Unix(1796659060, 0)

	body := vmtest.OTLPTraces(t,
		vmtest.Span{
			TraceID: "4bf92f3577b34da6a3ce929b0e0e4736",
			SpanID:  "00f067aa0ba902b7",
			Service: "tc-probe",
			Name:    "GET /cart",
			End:     end,
		},
		vmtest.Span{
			TraceID:      "4bf92f3577b34da6a3ce929b0e0e4736",
			SpanID:       "00f067aa0ba902b8",
			ParentSpanID: "00f067aa0ba902b7",
			Service:      `tc "backend"`,
			Name:         "SELECT cart",
			End:          end,
		},
	)
	require.JSONEq(t, `{"resourceSpans":[
		{
			"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"tc-probe"}}]},
			"scopeSpans":[{"scope":{"name":"tc"},"spans":[{
				"traceId":"4bf92f3577b34da6a3ce929b0e0e4736",
				"spanId":"00f067aa0ba902b7",
				"name":"GET /cart",
				"kind":2,
				"startTimeUnixNano":"1796659059900000000",
				"endTimeUnixNano":"1796659060000000000"
			}]}]
		},
		{
			"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"tc \"backend\""}}]},
			"scopeSpans":[{"scope":{"name":"tc"},"spans":[{
				"traceId":"4bf92f3577b34da6a3ce929b0e0e4736",
				"spanId":"00f067aa0ba902b8",
				"parentSpanId":"00f067aa0ba902b7",
				"name":"SELECT cart",
				"kind":2,
				"startTimeUnixNano":"1796659059900000000",
				"endTimeUnixNano":"1796659060000000000"
			}]}]
		}
	]}`, body)

	require.JSONEq(t, `{"resourceSpans":[]}`, vmtest.OTLPTraces(t))
}

func TestOTLPTraces_endsNow(t *testing.T) {
	before := time.Now()
	body := vmtest.OTLPTraces(t, vmtest.Span{TraceID: vmtest.NewTraceID(), SpanID: vmtest.NewSpanID()})
	after := time.Now()

	var req struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					StartTimeUnixNano string `json:"startTimeUnixNano"`
					EndTimeUnixNano   string `json:"endTimeUnixNano"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	require.Len(t, req.ResourceSpans, 1)
	require.Len(t, req.ResourceSpans[0].ScopeSpans, 1)
	require.Len(t, req.ResourceSpans[0].ScopeSpans[0].Spans, 1)
	span := req.ResourceSpans[0].ScopeSpans[0].Spans[0]

	start, err := strconv.ParseInt(span.StartTimeUnixNano, 10, 64)
	require.NoError(t, err)
	end, err := strconv.ParseInt(span.EndTimeUnixNano, 10, 64)
	require.NoError(t, err)

	require.GreaterOrEqual(t, end, before.UnixNano())
	require.LessOrEqual(t, end, after.UnixNano())
	require.Equal(t, 100*time.Millisecond, time.Duration(end-start))
}

func TestIngestSpans(t *testing.T) {
	spans := []vmtest.Span{{
		TraceID: "4bf92f3577b34da6a3ce929b0e0e4736",
		SpanID:  "00f067aa0ba902b7",
		Service: "tc",
		Name:    "op",
		End:     time.Unix(1796659060, 0),
	}}
	payload := vmtest.OTLPTraces(t, spans...)

	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		want := "POST /insert/opentelemetry/v1/traces application/json 123 " + payload
		if got := fmt.Sprintf("%s %s %s %s %s", r.Method, r.URL.RequestURI(), r.Header.Get("Content-Type"), r.Header.Get("AccountID"), body); got != want {
			http.Error(w, "unexpected request: "+got, http.StatusBadRequest)
		}
	})
	tracesURL := url + "/insert/opentelemetry/v1/traces"

	vmtest.IngestSpans(t, tracesURL, spans, vmtest.WithTenant(123, 0))

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.IngestSpans(ft, tracesURL, spans)
	})
	require.Contains(t, msg, "POST "+tracesURL+": unexpected request")
}

func TestJaegerTrace(t *testing.T) {
	const traceID = "4bf92f3577b34da6a3ce929b0e0e4736"

	// The responses of victoria-traces v0.13.0 for a trace with two spans,
	// and for a trace that it does not find.
	const (
		found = `{"data":[{"processes": {"p1":{"serviceName":"tc-backend","tags": []},"p2":{"serviceName":"tc-probe","tags": []}},` +
			`"spans": [{"duration":100000,"logs":[],"operationName":"SELECT cart","processID":"p1",` +
			`"references": [{"refType":"CHILD_OF","spanID":"00f067aa0ba902b7","traceID":"4bf92f3577b34da6a3ce929b0e0e4736"}],` +
			`"spanID":"00f067aa0ba902b8","startTime":1796659059900000,"tags": [{"key":"span.kind","type":"string","value":"server"},` +
			`{"key":"otel.scope.name","type":"string","value":"tc"},{"key":"error","type":"string","value":"unset"}],` +
			`"traceID":"4bf92f3577b34da6a3ce929b0e0e4736","warnings":null},` +
			`{"duration":100000,"logs":[],"operationName":"GET /cart","processID":"p2","references": [],"spanID":"00f067aa0ba902b7",` +
			`"startTime":1796659059900000,"tags": [{"key":"span.kind","type":"string","value":"server"},` +
			`{"key":"otel.scope.name","type":"string","value":"tc"},{"key":"error","type":"string","value":"unset"}],` +
			`"traceID":"4bf92f3577b34da6a3ce929b0e0e4736","warnings":null}],` +
			`"traceID":"4bf92f3577b34da6a3ce929b0e0e4736","warnings": null}],"errors":null,"limit": 0,"offset": 0,"total":1}`

		notFound = `{"data":[],"errors":[{"code":404,"msg":"trace not found"}],"limit": 0,"offset": 0,"total":0}`
	)

	// The trace is in the tenant 7:9; the made-up responses are served to
	// the default tenant.
	endpoint := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path + " " + r.Header.Get("AccountID") + ":" + r.Header.Get("ProjectID") {
		case "/select/jaeger/api/traces/" + traceID + " 7:9":
			fmt.Fprint(w, found)
		case "/select/jaeger/api/traces/00000000000000000000000000000002 :":
			// The trace of another ID.
			fmt.Fprint(w, found)
		case "/select/jaeger/api/traces/00000000000000000000000000000003 :":
			fmt.Fprint(w, `{"data":[{"traceID":"00000000000000000000000000000003"},{"traceID":"00000000000000000000000000000003"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, notFound)
		}
	})

	require.Equal(t, []vmtest.JaegerSpan{
		{SpanID: "00f067aa0ba902b8", Operation: "SELECT cart", Service: "tc-backend"},
		{SpanID: "00f067aa0ba902b7", Operation: "GET /cart", Service: "tc-probe"},
	}, vmtest.JaegerTrace(t, endpoint, traceID, vmtest.WithTenant(7, 9)))

	failures := []struct {
		name    string
		traceID string
		want    string
	}{
		{name: "not-found", traceID: "00000000000000000000000000000001", want: "trace not found"},
		{name: "another-tenant", traceID: traceID, want: "trace not found"},
		{name: "another-trace", traceID: "00000000000000000000000000000002", want: traceID},
		{name: "two-traces", traceID: "00000000000000000000000000000003", want: "traces with the ID 00000000000000000000000000000003"},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			msg := failure(t, func(ft vmtest.TestingT) {
				vmtest.JaegerTrace(ft, endpoint, tt.traceID)
			})
			require.Contains(t, msg, tt.want)
		})
	}
}
