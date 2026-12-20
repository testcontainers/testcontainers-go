package vmtest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	// spanDuration is how long a span of OTLPTraces lasts.
	spanDuration = 100 * time.Millisecond

	// spanKindServer is the value of SPAN_KIND_SERVER in OTLP.
	spanKindServer = 2
)

// Span is a span to send to VictoriaTraces.
type Span struct {
	// TraceID and SpanID are hex strings, see [NewTraceID] and [NewSpanID].
	TraceID string
	SpanID  string
	// ParentSpanID is empty for a root span.
	ParentSpanID string
	// Service is the "service.name" attribute of the resource of the span.
	Service string
	Name    string
	// End is when the span ended, 100ms after it started. If End is zero, the
	// span ends when [OTLPTraces] or [IngestSpans] is called.
	End time.Time
}

// NewTraceID returns a random trace ID: 32 hex digits.
func NewTraceID() string {
	return randomHex(16)
}

// NewSpanID returns a random span ID: 16 hex digits.
func NewSpanID() string {
	return randomHex(8)
}

// randomHex returns n random bytes as a hex string.
func randomHex(n int) string {
	b := make([]byte, n)
	// Read never returns an error.
	_, _ = rand.Read(b)

	return hex.EncodeToString(b)
}

// OTLPTraces returns an OTLP/JSON traces export request with the given spans,
// each one in a resource of its own. The spans are server spans of the
// instrumentation scope "tc".
func OTLPTraces(t TestingT, spans ...Span) string {
	t.Helper()

	now := time.Now()

	resourceSpans := make([]any, 0, len(spans))
	for _, s := range spans {
		end := s.End
		if end.IsZero() {
			end = now
		}

		span := map[string]any{
			"traceId":           s.TraceID,
			"spanId":            s.SpanID,
			"name":              s.Name,
			"kind":              spanKindServer,
			"startTimeUnixNano": strconv.FormatInt(end.Add(-spanDuration).UnixNano(), 10),
			"endTimeUnixNano":   strconv.FormatInt(end.UnixNano(), 10),
		}
		if s.ParentSpanID != "" {
			span["parentSpanId"] = s.ParentSpanID
		}

		resourceSpans = append(resourceSpans, map[string]any{
			"resource": map[string]any{
				"attributes": []any{
					map[string]any{"key": "service.name", "value": map[string]any{"stringValue": s.Service}},
				},
			},
			"scopeSpans": []any{
				map[string]any{"scope": map[string]any{"name": "tc"}, "spans": []any{span}},
			},
		})
	}

	body, err := json.Marshal(map[string]any{"resourceSpans": resourceSpans})
	require.NoError(t, err)

	return string(body)
}

// IngestSpans sends the spans, as an [OTLPTraces] request, to tracesURL, the
// OTLP/HTTP traces endpoint of VictoriaTraces or vtagent, and fails the test
// unless the status code is 200.
func IngestSpans(t TestingT, tracesURL string, spans []Span, opts ...RequestOption) {
	t.Helper()

	opts = append([]RequestOption{WithBody("application/json", OTLPTraces(t, spans...))}, opts...)

	status, body, sentURL := do(t, http.MethodPost, tracesURL, opts)
	require.Equalf(t, http.StatusOK, status, "POST %s: %s", sentURL, body)
}

// JaegerSpan is a span of a trace read with the Jaeger API.
type JaegerSpan struct {
	SpanID string
	// Operation is the name of the span.
	Operation string
	// Service is the service name of the process of the span.
	Service string
}

// JaegerTrace returns the spans of the trace with the given ID, read at
// endpoint+"/select/jaeger/api/traces/<traceID>", in the order of the
// response. It fails the test unless the response holds exactly this trace.
//
// VictoriaTraces answers 404 until the trace ID is in its index. It gets
// there after a delay that "-insert.indexFlushInterval" sets (20s by default)
// and that a flush does not skip, so a test that has just sent the spans
// calls JaegerTrace from [FlushUntil] or [Eventually].
func JaegerTrace(t TestingT, endpoint, traceID string, opts ...RequestOption) []JaegerSpan {
	t.Helper()

	var resp struct {
		Data []struct {
			TraceID string `json:"traceID"`
			Spans   []struct {
				SpanID        string `json:"spanID"`
				OperationName string `json:"operationName"`
				ProcessID     string `json:"processID"`
			} `json:"spans"`
			Processes map[string]struct {
				ServiceName string `json:"serviceName"`
			} `json:"processes"`
		} `json:"data"`
	}
	GetJSON(t, endpoint+"/select/jaeger/api/traces/"+traceID, &resp, opts...)

	require.Lenf(t, resp.Data, 1, "traces with the ID %s", traceID)
	trace := resp.Data[0]
	require.Equal(t, traceID, trace.TraceID)

	spans := make([]JaegerSpan, 0, len(trace.Spans))
	for _, s := range trace.Spans {
		spans = append(spans, JaegerSpan{
			SpanID:    s.SpanID,
			Operation: s.OperationName,
			Service:   trace.Processes[s.ProcessID].ServiceName,
		})
	}

	return spans
}
