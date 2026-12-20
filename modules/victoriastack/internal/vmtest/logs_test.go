package vmtest_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

func TestJSONLines(t *testing.T) {
	at := time.Date(2026, 12, 7, 15, 52, 40, 123456789, time.UTC)

	lines := vmtest.JSONLines(t,
		vmtest.LogEntry{Time: at, Msg: `first "quoted"`, App: "tc-app", Level: "info"},
		vmtest.LogEntry{Time: at.In(time.FixedZone("", 3*60*60)), Msg: "second", App: "tc-app"},
		vmtest.LogEntry{Msg: "without time"},
	)

	// Every entry is on a line of its own, which ends with a newline.
	entries := strings.Split(lines, "\n")
	require.Len(t, entries, 4)
	require.JSONEq(t, `{"_time":"2026-12-07T15:52:40.123456789Z","_msg":"first \"quoted\"","app":"tc-app","level":"info"}`, entries[0])
	require.JSONEq(t, `{"_time":"2026-12-07T18:52:40.123456789+03:00","_msg":"second","app":"tc-app"}`, entries[1])
	require.JSONEq(t, `{"_msg":"without time"}`, entries[2])
	require.Empty(t, entries[3])

	require.Empty(t, vmtest.JSONLines(t))
}

func TestIngestLogs(t *testing.T) {
	entries := []vmtest.LogEntry{{Msg: "first", App: "tc-app"}, {Msg: "second", App: "tc-app", Level: "info"}}

	const lines = `{"_msg":"first","app":"tc-app"}` + "\n" + `{"_msg":"second","app":"tc-app","level":"info"}` + "\n"

	// The server keeps the last request it got.
	var got atomic.Value
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/insert/jsonline" {
			http.Error(w, "unsupported path", http.StatusNotFound)
			return
		}

		body, _ := io.ReadAll(r.Body)
		got.Store(fmt.Sprintf("%s ?%s %s tenant=%s:%s stream=%s\n%s", r.Method, r.URL.RawQuery,
			r.Header.Get("Content-Type"), r.Header.Get("AccountID"), r.Header.Get("ProjectID"), r.Header.Get("VL-Stream-Fields"), body))
	})

	tests := []struct {
		name  string
		query string
		opts  []vmtest.RequestOption
		want  string
	}{
		{
			name: "app-is-the-stream-field",
			want: "POST ?_stream_fields=app application/stream+json tenant=: stream=\n" + lines,
		},
		{
			name:  "other-arguments-in-the-url",
			query: "?extra_fields=via%3Djsonline",
			opts:  []vmtest.RequestOption{vmtest.WithTenant(12, 34)},
			want:  "POST ?extra_fields=via%3Djsonline&_stream_fields=app application/stream+json tenant=12:34 stream=\n" + lines,
		},
		{
			name:  "stream-fields-in-the-url",
			query: "?_stream_fields=app,level",
			want:  "POST ?_stream_fields=app,level application/stream+json tenant=: stream=\n" + lines,
		},
		{
			name: "stream-fields-in-options",
			opts: []vmtest.RequestOption{vmtest.WithParam("_stream_fields", "level")},
			want: "POST ?_stream_fields=level application/stream+json tenant=: stream=\n" + lines,
		},
		{
			name: "stream-fields-in-header",
			opts: []vmtest.RequestOption{vmtest.WithHeader("VL-Stream-Fields", "level")},
			want: "POST ? application/stream+json tenant=: stream=level\n" + lines,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vmtest.IngestLogs(t, url+"/insert/jsonline"+tt.query, entries, tt.opts...)
			require.Equal(t, tt.want, got.Load())
		})
	}

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.IngestLogs(ft, url+"/insert/missing", entries)
	})
	require.Contains(t, msg, "POST "+url+"/insert/missing?_stream_fields=app: unsupported path")
}

// logsQLResponse is the response of victoria-logs v1.55.0 to the query
// "app:=ct-json or app:=ct-special".
const logsQLResponse = `{"_msg":"m4","_stream":"{app=\"ct-json\"}","_stream_id":"000000000000000005484b5efd67970a39c7ef2b49fd8309",` +
	`"_time":"2026-12-07T15:52:40Z","app":"ct-json"}` + "\n" +
	`{"_msg":"m5","_stream":"{app=\"ct-json\"}","_stream_id":"000000000000000005484b5efd67970a39c7ef2b49fd8309",` +
	`"_time":"2026-12-07T15:52:40Z","app":"ct-json"}` + "\n" +
	`{"_msg":"quote \" newline \n tab \t é","_stream":"{app=\"ct-special\"}","_stream_id":"00000000000000009b77c799eae52c1b7c3d7fc7e9a6ba2b",` +
	`"_time":"2026-12-07T15:52:40Z","app":"ct-special","n":"5","nested.a":"true"}` + "\n"

// serveLogsQL serves the LogsQL querying API. The responses to the queries
// with an "app" filter, and to a query that cannot be parsed, are those of
// victoria-logs v1.55.0. The other responses are made up, to check the
// arguments of a request and the failures.
func serveLogsQL(t *testing.T) string {
	t.Helper()

	return newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/select/logsql/query" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}

		args := r.URL.Query()
		switch args.Get("query") {
		case "app:=ct-json or app:=ct-special":
			fmt.Fprint(w, logsQLResponse)
		case "app:=nope":
		case "app:=ct-json | count() c":
			// The count in the tenant 12:34, or in the default one.
			if r.Header.Get("AccountID") == "12" && r.Header.Get("ProjectID") == "34" {
				fmt.Fprintln(w, `{"c":"0"}`)
				return
			}
			fmt.Fprintln(w, `{"c":"2"}`)
		case "app:=nope | count() c":
			fmt.Fprintln(w, `{"c":"0"}`)
		case "extra":
			fmt.Fprintf(w, "{\"arg\":%q}\n", args.Get("disable_latency_offset"))
		case "broken":
			fmt.Fprintln(w, `{"_msg":`)
		case "broken | count() c":
		case "words | count() c":
			fmt.Fprintln(w, `{"c":"many"}`)
		default:
			http.Error(w, "cannot parse `query` arg ["+args.Get("query")+"]: missing query; context: [|]", http.StatusBadRequest)
		}
	})
}

func TestLogsQL(t *testing.T) {
	endpoint := serveLogsQL(t)

	const (
		jsonStreamID    = "000000000000000005484b5efd67970a39c7ef2b49fd8309"
		specialStreamID = "00000000000000009b77c799eae52c1b7c3d7fc7e9a6ba2b"
	)

	// Every field of a row is a string.
	require.Equal(t, []map[string]string{
		{"_time": "2026-12-07T15:52:40Z", "_msg": "m4", "app": "ct-json", "_stream": `{app="ct-json"}`, "_stream_id": jsonStreamID},
		{"_time": "2026-12-07T15:52:40Z", "_msg": "m5", "app": "ct-json", "_stream": `{app="ct-json"}`, "_stream_id": jsonStreamID},
		{
			"_time":      "2026-12-07T15:52:40Z",
			"_msg":       "quote \" newline \n tab \t é",
			"app":        "ct-special",
			"_stream":    `{app="ct-special"}`,
			"_stream_id": specialStreamID,
			"n":          "5",
			"nested.a":   "true",
		},
	}, vmtest.LogsQL(t, endpoint, "app:=ct-json or app:=ct-special"))

	// The response is empty if nothing matches.
	require.Empty(t, vmtest.LogsQL(t, endpoint, "app:=nope"))

	// The options add arguments to the query.
	rows := vmtest.LogsQL(t, endpoint, "extra", vmtest.WithParam("disable_latency_offset", "1"))
	require.Equal(t, []map[string]string{{"arg": "1"}}, rows)

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.LogsQL(ft, endpoint, "|||")
	})
	require.Contains(t, msg, "cannot parse `query` arg [|||]")

	msg = failure(t, func(ft vmtest.TestingT) {
		vmtest.LogsQL(ft, endpoint, "broken")
	})
	require.Contains(t, msg, `of the query "broken"`)
}

func TestLogsQLCount(t *testing.T) {
	endpoint := serveLogsQL(t)

	require.Equal(t, 2, vmtest.LogsQLCount(t, endpoint, "app:=ct-json"))
	require.Zero(t, vmtest.LogsQLCount(t, endpoint, "app:=ct-json", vmtest.WithTenant(12, 34)))
	require.Zero(t, vmtest.LogsQLCount(t, endpoint, "app:=nope"))

	failures := []struct {
		name  string
		query string
		want  string
	}{
		{name: "invalid-query", query: "|||", want: "cannot parse `query` arg [||| | count() c]"},
		{name: "no-rows", query: "broken", want: `the count of the query "broken"`},
		{name: "not-a-number", query: "words", want: `the count of the query "words"`},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			msg := failure(t, func(ft vmtest.TestingT) {
				vmtest.LogsQLCount(ft, endpoint, tt.query)
			})
			require.Contains(t, msg, tt.want)
		})
	}
}
