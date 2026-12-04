package vmtest

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stretchr/testify/require"
)

// LogEntry is a log entry in the JSON lines format of VictoriaLogs.
type LogEntry struct {
	// Time is the timestamp of the entry. VictoriaLogs uses the ingestion
	// time for an entry without a timestamp.
	Time time.Time `json:"_time,omitzero"`
	Msg  string    `json:"_msg"`

	// App and Level are the "app" and "level" fields of the entry, left out
	// when empty. [IngestLogs] uses "app" as the default log stream field.
	App   string `json:"app,omitempty"`
	Level string `json:"level,omitempty"`
}

// JSONLines encodes the entries in the JSON lines format: one JSON object per
// line.
func JSONLines(t TestingT, entries ...LogEntry) string {
	t.Helper()

	var lines strings.Builder
	for _, entry := range entries {
		line, err := json.Marshal(entry)
		require.NoError(t, err)

		lines.Write(line)
		lines.WriteByte('\n')
	}

	return lines.String()
}

// IngestLogs sends the entries to insertURL, the JSON lines endpoint of
// VictoriaLogs or vlagent, and fails the test unless the status code is 200.
//
// The default stream field is "app". The caller can set _stream_fields in
// the URL or request options, or supply the VL-Stream-Fields header.
func IngestLogs(t TestingT, insertURL string, entries []LogEntry, opts ...RequestOption) {
	t.Helper()

	requestOpts := make([]RequestOption, 0, len(opts)+2)
	requestOpts = append(requestOpts, WithBody("application/stream+json", JSONLines(t, entries...)))
	requestOpts = append(requestOpts, opts...)
	requestOpts = append(requestOpts, func(r *request) {
		if !r.url.Query().Has("_stream_fields") && len(r.header.Values("VL-Stream-Fields")) == 0 {
			WithParam("_stream_fields", "app")(r)
		}
	})

	status, body, sentURL := do(t, http.MethodPost, insertURL, requestOpts)
	require.Equalf(t, http.StatusOK, status, "POST %s: %s", sentURL, body)
}

// LogsQL runs a LogsQL query at endpoint+"/select/logsql/query" and returns
// the rows of the result: the fields of each row by name. VictoriaLogs and
// VictoriaTraces both serve this API.
func LogsQL(t TestingT, endpoint, query string, opts ...RequestOption) []map[string]string {
	t.Helper()

	opts = append([]RequestOption{WithParam("query", query)}, opts...)
	body := Get(t, endpoint+"/select/logsql/query", opts...)

	// The response has one JSON object per row, and is empty if the result
	// has no rows.
	var rows []map[string]string
	for line := range strings.Lines(body) {
		var row map[string]string
		require.NoErrorf(t, json.Unmarshal([]byte(line), &row), "decode the row %q of the query %q", line, query)
		rows = append(rows, row)
	}

	return rows
}

// LogsQLCount returns the number of rows that the LogsQL query selects, by
// adding a "count()" pipe to the query.
func LogsQLCount(t TestingT, endpoint, query string, opts ...RequestOption) int {
	t.Helper()

	rows := LogsQL(t, endpoint, query+" | count() c", opts...)
	require.Lenf(t, rows, 1, "the count of the query %q", query)

	count, err := strconv.Atoi(rows[0]["c"])
	require.NoErrorf(t, err, "the count of the query %q: %v", query, rows[0])

	return count
}
