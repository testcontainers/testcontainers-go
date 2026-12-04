package vmtest_test

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

func TestImportPrometheus(t *testing.T) {
	const data = "tc_metric{job=\"a\"} 42 1796659035000\n"

	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, hasContentType := r.Header["Content-Type"]
		want := "POST /insert/0/prometheus/api/v1/import/prometheus?extra_label=job%3Ddemo " + data
		if got := fmt.Sprintf("%s %s %s", r.Method, r.URL.RequestURI(), body); got != want || hasContentType {
			http.Error(w, "unexpected request: "+got, http.StatusBadRequest)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	})

	vmtest.ImportPrometheus(t, url+"/insert/0/prometheus", data, vmtest.WithParam("extra_label", "job=demo"))

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.ImportPrometheus(ft, url, data)
	})
	require.Contains(t, msg, "POST "+url+"/api/v1/import/prometheus: unexpected request")
}

// Responses of victoria-metrics v1.157.0, a single node.
const (
	queryResponse = `{"status":"success","data":{"resultType":"vector","result":[` +
		`{"metric":{"__name__":"tc_probe","job":"a","q":"x\"y"},"value":[1796659040,"42"]},` +
		`{"metric":{"__name__":"tc_probe","job":"b"},"value":[1796659040,"7.5"]}]},` +
		`"stats":{"seriesFetched": "2","executionTimeMsec":4}}`

	emptyQueryResponse = `{"status":"success","data":{"resultType":"vector","result":[]},` +
		`"stats":{"seriesFetched": "0","executionTimeMsec":0}}`

	infQueryResponse = `{"status":"success","data":{"resultType":"vector","result":[` +
		`{"metric":{},"value":[1796659040,"+Inf"]}]},"stats":{"seriesFetched": "0","executionTimeMsec":0}}`

	queryError = `{"status":"error","errorType":"400","error":"error when executing query=\"sum(\" ` +
		`for (time=1796659010621, step=300000): singleExpr: unexpected token \"\"; want \"(\", \"{\", \"-\", \"+\"; unparsed data: \"\""}`

	rangeQueryResponse = `{"status":"success","data":{"resultType":"matrix","result":[` +
		`{"metric":{"__name__":"tc_probe","job":"a","q":"x\"y"},"values":[[1796659040,"42"]]},` +
		`{"metric":{"__name__":"tc_probe","job":"b"},"values":[[1796659040,"7.5"]]}]},` +
		`"stats":{"seriesFetched": "2","executionTimeMsec":3}}`
)

// Responses of vmselect v1.157.0-cluster. It returned the partial one while
// one of its two storage nodes was stopped.
const (
	clusterQueryResponse = `{"status":"success","isPartial":false,"data":{"resultType":"vector","result":[]},` +
		`"stats":{"seriesFetched": "0","executionTimeMsec":5}}`

	partialQueryResponse = `{"status":"success","isPartial":true,"data":{"resultType":"vector","result":[]},` +
		`"stats":{"seriesFetched": "0","executionTimeMsec":0}}`

	clusterRangeQueryResponse = `{"status":"success","isPartial":false,"data":{"resultType":"matrix","result":[` +
		`{"metric":{},"values":[[1796659887.25,"1"],[1796659947.25,"1"]]}]},` +
		`"stats":{"seriesFetched": "0","executionTimeMsec":0}}`
)

// serveQueries serves the Prometheus querying API of a single node at
// "/api/v1" and the one of vmselect at "/select/0/prometheus/api/v1". It
// chooses the response by the "query" argument.
func serveQueries(t *testing.T) string {
	t.Helper()

	return newServer(t, func(w http.ResponseWriter, r *http.Request) {
		args := r.URL.Query()

		switch query := args.Get("query"); r.URL.Path + " " + query {
		case "/api/v1/query tc_probe":
			if got := r.URL.RawQuery; got != "query=tc_probe&latency_offset=1ms" {
				http.Error(w, "unexpected arguments: "+got, http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, queryResponse)
		case "/api/v1/query tc_missing":
			fmt.Fprint(w, emptyQueryResponse)
		case "/api/v1/query vector(1)/vector(0)":
			fmt.Fprint(w, infQueryResponse)
		case "/api/v1/query sum(":
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, queryError)
		case "/api/v1/query failed":
			fmt.Fprint(w, `{"status":"error","error":"it failed"}`)
		case "/api/v1/query text":
			fmt.Fprint(w, "not JSON")
		case "/api/v1/query value":
			// A result whose value is the "value" argument of the request.
			fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[`+
				`{"metric":{},"value":%s}]}}`, args.Get("value"))
		case "/api/v1/query_range tc_probe":
			fmt.Fprint(w, rangeQueryResponse)
		case "/api/v1/query_range step":
			// A series whose label holds the step of the request.
			fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[`+
				`{"metric":{"step":%q},"values":[]}]}}`, args.Get("step"))
		case "/select/0/prometheus/api/v1/query up":
			fmt.Fprint(w, clusterQueryResponse)
		case "/select/0/prometheus/api/v1/query_range vector(1)":
			if got := r.URL.RawQuery; got != "query=vector%281%29&start=1796659887.250&end=1796660007.000&step=60&nocache=1" {
				http.Error(w, "unexpected arguments: "+got, http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, clusterRangeQueryResponse)
		default:
			http.Error(w, "unexpected request: "+r.URL.RequestURI(), http.StatusNotFound)
		}
	})
}

func TestQuery(t *testing.T) {
	url := serveQueries(t)

	t.Run("samples", func(t *testing.T) {
		// The arguments of the options follow the query.
		samples := vmtest.Query(t, url, "tc_probe", vmtest.WithParam("latency_offset", "1ms"))
		require.Equal(t, []vmtest.Sample{
			{Metric: map[string]string{"__name__": "tc_probe", "job": "a", "q": `x"y`}, Value: "42"},
			{Metric: map[string]string{"__name__": "tc_probe", "job": "b"}, Value: "7.5"},
		}, samples)
	})

	t.Run("no-samples", func(t *testing.T) {
		require.Empty(t, vmtest.Query(t, url, "tc_missing"))
	})

	t.Run("no-labels", func(t *testing.T) {
		samples := vmtest.Query(t, url, "vector(1)/vector(0)")
		require.Equal(t, []vmtest.Sample{{Metric: map[string]string{}, Value: "+Inf"}}, samples)
	})

	t.Run("cluster", func(t *testing.T) {
		// vmselect tells whether its response is partial.
		require.Empty(t, vmtest.Query(t, url+"/select/0/prometheus", "up"))
	})

	t.Run("partial-response", func(t *testing.T) {
		degraded := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, partialQueryResponse)
		})

		msg := failure(t, func(ft vmtest.TestingT) {
			vmtest.Query(ft, degraded+"/select/0/prometheus", "up")
		})
		require.Contains(t, msg, `partial response to the query "up"`)
	})

	failures := []struct {
		name  string
		query string
		want  string
	}{
		{name: "invalid-query", query: "sum(", want: "singleExpr: unexpected token"},
		{name: "error-status", query: "failed", want: `status of the query "failed": {"status":"error","error":"it failed"}`},
		{name: "not-json", query: "text", want: `decode the response of the query "text": not JSON`},
		{name: "not-found", query: "unknown", want: "unexpected request: /api/v1/query?query=unknown"},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			msg := failure(t, func(ft vmtest.TestingT) {
				vmtest.Query(ft, url, tt.query)
			})
			require.Contains(t, msg, tt.want)
		})
	}
}

func TestQuery_invalidValue(t *testing.T) {
	url := serveQueries(t)

	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "without-value", value: `[1796659040]`, want: "want a [timestamp, value] pair, got [1796659040]"},
		{name: "not-a-pair", value: `"42"`, want: `decode the result of the query "value"`},
		{name: "not-a-string", value: `[1796659040,42]`, want: "decode the value of the pair [1796659040,42]"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := failure(t, func(ft vmtest.TestingT) {
				vmtest.Query(ft, url, "value", vmtest.WithParam("value", tt.value))
			})
			require.Contains(t, msg, tt.want)
		})
	}
}

func TestQueryRange(t *testing.T) {
	url := serveQueries(t)

	start := time.Unix(1796659887, 250e6)
	end := time.Unix(1796660007, 0)

	series := vmtest.QueryRange(t, url, "tc_probe", start, end, time.Minute)
	require.Equal(t, []vmtest.Series{
		{Metric: map[string]string{"__name__": "tc_probe", "job": "a", "q": `x"y`}, Values: []string{"42"}},
		{Metric: map[string]string{"__name__": "tc_probe", "job": "b"}, Values: []string{"7.5"}},
	}, series)

	// The time range and the step are sent in seconds, before the arguments
	// of the options.
	series = vmtest.QueryRange(t, url+"/select/0/prometheus", "vector(1)", start, end, time.Minute, vmtest.WithParam("nocache", "1"))
	require.Equal(t, []vmtest.Series{{Metric: map[string]string{}, Values: []string{"1", "1"}}}, series)

	series = vmtest.QueryRange(t, url, "step", start, end, 1500*time.Millisecond)
	require.Equal(t, []vmtest.Series{{Metric: map[string]string{"step": "1.5"}, Values: []string{}}}, series)

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.QueryRange(ft, url, "unknown", start, end, time.Minute)
	})
	require.Contains(t, msg, "unexpected request: /api/v1/query_range?query=unknown")
}

func TestExport(t *testing.T) {
	// A response of victoria-metrics v1.157.0.
	const exported = `{"metric":{"__name__":"tc_probe3"},"values":[1],"timestamps":[1796659035000]}
{"metric":{"__name__":"tc_probe","job":"b"},"values":[7.5],"timestamps":[1796659035000]}
{"metric":{"__name__":"tc_probe","job":"a","q":"x\"y"},"values":[42],"timestamps":[1796659035000]}
{"metric":{"__name__":"tc_probe2"},"values":[1],"timestamps":[1796659035000]}
`

	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/export" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}

		switch r.URL.Query().Get("match[]") {
		case `{__name__=~"tc_probe.*"}`:
			fmt.Fprint(w, exported)
		case "tc_missing":
		case "tc_special":
			fmt.Fprintln(w, `{"metric":{},"values":[null,"Infinity","-Infinity"],"timestamps":[1,2,3]}`)
		case "tc_broken":
			fmt.Fprint(w, "{\"metric\":\n")
		case "tc_start":
			// A series whose label holds the "start" argument of the request.
			fmt.Fprintf(w, "{\"metric\":{\"start\":%q},\"values\":[],\"timestamps\":[]}\n", r.URL.Query().Get("start"))
		default:
			http.Error(w, "cannot parse matches[]", http.StatusBadRequest)
		}
	})

	timestamps := []int64{1796659035000}
	require.Equal(t, []vmtest.ExportedSeries{
		{Metric: map[string]string{"__name__": "tc_probe3"}, Values: []float64{1}, Timestamps: timestamps},
		{Metric: map[string]string{"__name__": "tc_probe", "job": "b"}, Values: []float64{7.5}, Timestamps: timestamps},
		{Metric: map[string]string{"__name__": "tc_probe", "job": "a", "q": `x"y`}, Values: []float64{42}, Timestamps: timestamps},
		{Metric: map[string]string{"__name__": "tc_probe2"}, Values: []float64{1}, Timestamps: timestamps},
	}, vmtest.Export(t, url, `{__name__=~"tc_probe.*"}`))

	special := vmtest.Export(t, url, "tc_special")
	require.Len(t, special, 1)
	require.Len(t, special[0].Values, 3)
	require.True(t, math.IsNaN(special[0].Values[0]))
	require.Equal(t, []float64{math.Inf(1), math.Inf(-1)}, special[0].Values[1:])

	// The response is empty if no series matches.
	require.Empty(t, vmtest.Export(t, url, "tc_missing"))

	// The options add arguments to the request.
	series := vmtest.Export(t, url, "tc_start", vmtest.WithParam("start", "1796659000"))
	require.Equal(t, []vmtest.ExportedSeries{
		{Metric: map[string]string{"start": "1796659000"}, Values: []float64{}, Timestamps: []int64{}},
	}, series)

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.Export(ft, url, "tc_broken")
	})
	require.Contains(t, msg, "decode the exported series")

	msg = failure(t, func(ft vmtest.TestingT) {
		vmtest.Export(ft, url, "{")
	})
	require.Contains(t, msg, "cannot parse matches[]")
}

func TestMetricValues(t *testing.T) {
	const page = `vm_rows_inserted_total{type="influx"} 3
vm_rows_inserted_total{type="native"} 4.5
vm_rows{type="indexdb/file"} 12
vm_rows{type="storage/small", note="a b } c"} 7 1796659035000
vm_rows2 100
vm_alerts{expr="vm_rows{type=\"a\"} > 1"} 5
vm_vminsert_metrics_read_total 40
process_start_time_seconds 1.796659035e+09
# HELP vm_rows a comment
vm_rows_broken{type="a"
vm_rows_text{type="a"} many
vm_rows_cut{type="a"}
`

	// "vm_rows2" and "vm_alerts" are other metrics, although the name of the
	// first one starts with "vm_rows" and a label of the second one holds it.
	require.Equal(t, map[string]float64{
		`vm_rows{type="indexdb/file"}`:                  12,
		`vm_rows{type="storage/small", note="a b } c"}`: 7,
	}, vmtest.MetricValues(page, "vm_rows"))

	require.Equal(t, map[string]float64{
		`vm_rows_inserted_total{type="influx"}`: 3,
		`vm_rows_inserted_total{type="native"}`: 4.5,
	}, vmtest.MetricValues(page, "vm_rows_inserted_total"))

	// A series without labels.
	require.Equal(t, map[string]float64{"vm_vminsert_metrics_read_total": 40}, vmtest.MetricValues(page, "vm_vminsert_metrics_read_total"))
	require.Equal(t, map[string]float64{"process_start_time_seconds": 1796659035}, vmtest.MetricValues(page, "process_start_time_seconds"))

	// Lines that are not samples of the metric.
	require.Empty(t, vmtest.MetricValues(page, "vm_rows_broken"))
	require.Empty(t, vmtest.MetricValues(page, "vm_rows_text"))
	require.Empty(t, vmtest.MetricValues(page, "vm_rows_cut"))
	require.Empty(t, vmtest.MetricValues(page, "vm_missing"))
	require.Empty(t, vmtest.MetricValues(page, "HELP"))

	require.InDelta(t, 19, vmtest.MetricSum(page, "vm_rows"), 0)
	require.InDelta(t, 7.5, vmtest.MetricSum(page, "vm_rows_inserted_total"), 0)
	require.InDelta(t, 40, vmtest.MetricSum(page, "vm_vminsert_metrics_read_total"), 0)
	require.Zero(t, vmtest.MetricSum(page, "vm_missing"))
}
