package vmtest

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stretchr/testify/require"
)

// ImportPrometheus sends data, in the Prometheus text exposition format, to
// baseURL+"/api/v1/import/prometheus", and fails the test unless the status
// code is 204.
//
// baseURL is the HTTP endpoint of a single-node VictoriaMetrics or of
// vmagent, or the URL that the InsertURL method of a vminsert container or of
// a cluster returns for a tenant.
func ImportPrometheus(t TestingT, baseURL, data string, opts ...RequestOption) {
	t.Helper()

	opts = append([]RequestOption{WithBody("", data)}, opts...)

	status, body, sentURL := do(t, http.MethodPost, baseURL+"/api/v1/import/prometheus", opts)
	require.Equalf(t, http.StatusNoContent, status, "POST %s: %s", sentURL, body)
}

// Sample is a time series of the result of an instant query.
type Sample struct {
	// Metric holds the labels of the series. The name of the metric, if the
	// series has one, is the "__name__" label.
	Metric map[string]string
	// Value is the value as the API returns it, e.g. "42" or "0.5".
	Value string
}

// Series is a time series of the result of a range query.
type Series struct {
	// Metric holds the labels of the series, like [Sample.Metric].
	Metric map[string]string
	// Values holds the values of the points in time order, as the API
	// returns them, e.g. "42" or "0.5".
	Values []string
}

// Query runs an instant query at baseURL+"/api/v1/query" and returns the
// series of the result. It fails the test if the query fails, or if the
// response is marked as partial, which vmselect does when a part of its
// storage nodes is unavailable.
//
// baseURL is the HTTP endpoint of a single-node VictoriaMetrics, or the URL
// that the SelectURL method of a vmselect container or of a cluster returns
// for a tenant.
//
// The other arguments of the API are passed as options. By default a query
// does not see the samples of the last 30 seconds: pass
// WithParam("latency_offset", "1ms") to query the data that the test has
// just written.
func Query(t TestingT, baseURL, query string, opts ...RequestOption) []Sample {
	t.Helper()

	var result []struct {
		Metric map[string]string `json:"metric"`
		Value  point             `json:"value"`
	}
	runQuery(t, baseURL+"/api/v1/query", query, opts, &result)

	samples := make([]Sample, 0, len(result))
	for _, r := range result {
		samples = append(samples, Sample{Metric: r.Metric, Value: string(r.Value)})
	}

	return samples
}

// QueryRange runs a range query at baseURL+"/api/v1/query_range", from start
// to end with the given step, and returns the series of the result. It takes
// the same baseURL and options as [Query], and fails the test in the same
// cases.
func QueryRange(t TestingT, baseURL, query string, start, end time.Time, step time.Duration, opts ...RequestOption) []Series {
	t.Helper()

	opts = append([]RequestOption{
		WithParam("start", formatTime(start)),
		WithParam("end", formatTime(end)),
		WithParam("step", strconv.FormatFloat(step.Seconds(), 'f', -1, 64)),
	}, opts...)

	var result []struct {
		Metric map[string]string `json:"metric"`
		Values []point           `json:"values"`
	}
	runQuery(t, baseURL+"/api/v1/query_range", query, opts, &result)

	series := make([]Series, 0, len(result))
	for _, r := range result {
		values := make([]string, 0, len(r.Values))
		for _, p := range r.Values {
			values = append(values, string(p))
		}
		series = append(series, Series{Metric: r.Metric, Values: values})
	}

	return series
}

// runQuery sends a query to an endpoint of the Prometheus querying API and
// decodes the "data.result" field of the response into result.
func runQuery(t TestingT, queryURL, query string, opts []RequestOption, result any) {
	t.Helper()

	opts = append([]RequestOption{WithParam("query", query)}, opts...)

	var resp struct {
		Status    string `json:"status"`
		IsPartial bool   `json:"isPartial"`
		Data      struct {
			Result json.RawMessage `json:"result"`
		} `json:"data"`
	}
	body, _ := get(t, queryURL, opts)
	require.NoErrorf(t, json.Unmarshal([]byte(body), &resp), "decode the response of the query %q: %s", query, body)
	require.Equalf(t, "success", resp.Status, "status of the query %q: %s", query, body)
	require.Falsef(t, resp.IsPartial, "partial response to the query %q: %s", query, body)
	require.NoErrorf(t, json.Unmarshal(resp.Data.Result, result), "decode the result of the query %q: %s", query, body)
}

// formatTime formats a time as a Unix timestamp in seconds, with
// milliseconds as the fraction.
func formatTime(t time.Time) string {
	return strconv.FormatFloat(float64(t.UnixMilli())/1e3, 'f', 3, 64)
}

// point is the value of a [timestamp, "value"] pair of the Prometheus
// querying API.
type point string

func (p *point) UnmarshalJSON(data []byte) error {
	var pair []json.RawMessage
	if err := json.Unmarshal(data, &pair); err != nil {
		return err
	}

	if len(pair) != 2 {
		return fmt.Errorf("want a [timestamp, value] pair, got %s", data)
	}

	var value string
	if err := json.Unmarshal(pair[1], &value); err != nil {
		return fmt.Errorf("decode the value of the pair %s: %w", data, err)
	}

	*p = point(value)

	return nil
}

// ExportedSeries is a time series returned by the export API.
type ExportedSeries struct {
	// Metric holds the labels of the series, like [Sample.Metric].
	Metric map[string]string `json:"metric"`
	// Values and Timestamps hold the raw samples of the series; the
	// timestamps are in milliseconds.
	Values     []float64 `json:"values"`
	Timestamps []int64   `json:"timestamps"`
}

// UnmarshalJSON handles VictoriaMetrics' export representation of non-finite
// samples. Ordinary samples are JSON numbers, NaN is null, and infinities
// are strings.
func (s *ExportedSeries) UnmarshalJSON(data []byte) error {
	var row struct {
		Metric     map[string]string `json:"metric"`
		Values     []json.RawMessage `json:"values"`
		Timestamps []int64           `json:"timestamps"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	values := make([]float64, len(row.Values))
	for i, raw := range row.Values {
		switch string(raw) {
		case "null":
			values[i] = math.NaN()
		case `"Infinity"`:
			values[i] = math.Inf(1)
		case `"-Infinity"`:
			values[i] = math.Inf(-1)
		default:
			if err := json.Unmarshal(raw, &values[i]); err != nil {
				return fmt.Errorf("decode sample %d: %w", i, err)
			}
		}
	}
	*s = ExportedSeries{Metric: row.Metric, Values: values, Timestamps: row.Timestamps}
	return nil
}

// Export returns the series that match the selector, with their raw samples,
// read at baseURL+"/api/v1/export". The series are in no particular order.
// Export takes the same baseURL as [Query]. Unlike Query, it returns the
// samples of the last 30 seconds without any option.
func Export(t TestingT, baseURL, selector string, opts ...RequestOption) []ExportedSeries {
	t.Helper()

	opts = append([]RequestOption{WithParam("match[]", selector)}, opts...)
	body := Get(t, baseURL+"/api/v1/export", opts...)

	// The response has one JSON object per line, and no line if no series
	// matches.
	var series []ExportedSeries
	for line := range strings.Lines(body) {
		var s ExportedSeries
		require.NoErrorf(t, json.Unmarshal([]byte(line), &s), "decode the exported series %q", line)
		series = append(series, s)
	}

	return series
}

// MetricValues returns the samples of the metric with the given name on the
// "/metrics" page of a component. The key is the series as written on the
// page, e.g. `vm_rows{type="indexdb"}`, or the bare name if the series has no
// labels.
func MetricValues(page, name string) map[string]float64 {
	values := map[string]float64{}
	for line := range strings.Lines(page) {
		// The series ends with its labels, if it has any. A label value can
		// hold any character, but nothing after the labels holds a brace.
		end := len(name)
		switch {
		case strings.HasPrefix(line, name+"{"):
			end = strings.LastIndexByte(line, '}') + 1
		case !strings.HasPrefix(line, name+" "):
			continue
		}

		// The value can be followed by a timestamp.
		fields := strings.Fields(line[end:])
		if end == 0 || len(fields) == 0 {
			continue
		}

		value, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}

		values[line[:end]] = value
	}

	return values
}

// MetricSum returns the sum of the samples that [MetricValues] returns: 0 if
// the page does not have the metric.
func MetricSum(page, name string) float64 {
	var sum float64
	for _, value := range MetricValues(page, name) {
		sum += value
	}

	return sum
}
