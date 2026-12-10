package vmtest_test

import (
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

// echo answers with the request it got, written like an HTTP message: the
// method and the URL, the headers of the request that are in the given list,
// an empty line and the body.
func echo(headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s %s\n", r.Method, r.URL.RequestURI())
		for _, name := range headers {
			for _, value := range r.Header.Values(name) {
				fmt.Fprintf(w, "%s: %s\n", name, value)
			}
		}
		fmt.Fprintln(w)

		_, _ = io.Copy(w, r.Body)
	}
}

func TestDo(t *testing.T) {
	url := newServer(t, echo("Content-Type", "AccountID", "ProjectID", "X-Test"))

	tests := []struct {
		name   string
		method string
		path   string
		opts   []vmtest.RequestOption
		want   string
	}{
		{
			name:   "get",
			method: http.MethodGet,
			path:   "/health",
			want:   "GET /health\n\n",
		},
		{
			name:   "body",
			method: http.MethodPost,
			path:   "/insert",
			opts:   []vmtest.RequestOption{vmtest.WithBody("application/json", `{"a":1}`)},
			want:   "POST /insert\nContent-Type: application/json\n\n" + `{"a":1}`,
		},
		{
			name:   "body-without-content-type",
			method: http.MethodPost,
			path:   "/insert",
			opts:   []vmtest.RequestOption{vmtest.WithBody("application/json", "{}"), vmtest.WithBody("", "metric 1\n")},
			want:   "POST /insert\n\nmetric 1\n",
		},
		{
			name:   "headers",
			method: http.MethodGet,
			path:   "/",
			opts: []vmtest.RequestOption{
				vmtest.WithHeader("X-Test", "first"),
				vmtest.WithTenant(12, 34),
				// The last value of a header wins.
				vmtest.WithHeader("X-Test", "second"),
			},
			want: "GET /\nAccountID: 12\nProjectID: 34\nX-Test: second\n\n",
		},
		{
			name:   "params",
			method: http.MethodGet,
			path:   "/api/v1/query",
			opts: []vmtest.RequestOption{
				vmtest.WithParam("query", `up{job="a b"} + 1`),
				vmtest.WithParam("match[]", "a"),
				vmtest.WithParam("match[]", "b"),
			},
			want: "GET /api/v1/query?query=up%7Bjob%3D%22a+b%22%7D+%2B+1&match%5B%5D=a&match%5B%5D=b\n\n",
		},
		{
			name:   "params-after-the-query-of-the-url",
			method: http.MethodPost,
			path:   "/insert/jsonline?_stream_fields=app",
			opts:   []vmtest.RequestOption{vmtest.WithParam("debug", "1")},
			want:   "POST /insert/jsonline?_stream_fields=app&debug=1\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := vmtest.Do(t, tt.method, url+tt.path, tt.opts...)
			require.Equal(t, http.StatusOK, status)
			require.Equal(t, tt.want, body)
		})
	}
}

func TestDo_status(t *testing.T) {
	url := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no such tenant", http.StatusBadRequest)
	})

	// Do leaves the check of the status code to the test.
	status, body := vmtest.Do(t, http.MethodGet, url)
	require.Equal(t, http.StatusBadRequest, status)
	require.Equal(t, "no such tenant\n", body)
}

func TestDo_connectionClosed(t *testing.T) {
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cut" {
			// Send the headers and a part of the body that they announce.
			w.Header().Set("Content-Length", "100")
			fmt.Fprint(w, "partial")
			_ = http.NewResponseController(w).Flush()
		}

		// Close the connection.
		panic(http.ErrAbortHandler)
	})

	// The connection is closed without a response.
	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.Do(ft, http.MethodGet, url+"/health")
	})
	require.Contains(t, msg, url+"/health")

	// The connection is closed in the middle of the body.
	msg = failure(t, func(ft vmtest.TestingT) {
		vmtest.Do(ft, http.MethodGet, url+"/cut")
	})
	require.Contains(t, msg, "read the response of GET "+url+"/cut")
}

func TestDo_timeout(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	url := newServer(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	// Let the handler return before the server is closed.
	t.Cleanup(func() { close(release) })

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.Do(ft, http.MethodGet, url+"/slow")
	})
	require.Contains(t, msg, url+"/slow")
	require.Contains(t, msg, "context deadline exceeded")
}

func TestGet(t *testing.T) {
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.Error(w, "unsupported path", http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, "OK %s %s", r.Method, r.URL.RawQuery)
	})

	require.Equal(t, "OK GET a=b", vmtest.Get(t, url+"/health", vmtest.WithParam("a", "b")))

	// The failure shows the request, the status code and the response.
	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.Get(ft, url+"/metrics", vmtest.WithParam("a", "b"))
	})
	require.Contains(t, msg, "GET "+url+"/metrics?a=b: unsupported path")
	require.Contains(t, msg, "404")
}

func TestGetJSON(t *testing.T) {
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			fmt.Fprintf(w, `{"status":"success","data":[%q]}`, r.URL.Query().Get("name"))
		case "/text":
			fmt.Fprint(w, "not JSON")
		default:
			http.Error(w, "unsupported path", http.StatusNotFound)
		}
	})

	var resp struct {
		Status string   `json:"status"`
		Data   []string `json:"data"`
	}
	vmtest.GetJSON(t, url+"/json", &resp, vmtest.WithParam("name", "a"))
	require.Equal(t, "success", resp.Status)
	require.Equal(t, []string{"a"}, resp.Data)

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.GetJSON(ft, url+"/text", &resp)
	})
	require.Contains(t, msg, "decode the response of GET "+url+"/text: not JSON")

	msg = failure(t, func(ft vmtest.TestingT) {
		vmtest.GetJSON(ft, url+"/missing", &resp)
	})
	require.Contains(t, msg, "unsupported path")
}
