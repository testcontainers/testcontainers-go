package vmtest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/stretchr/testify/require"
)

// RequestOption changes a request sent by a helper of this package.
type RequestOption func(*request)

// request holds what the options add to a request.
type request struct {
	header http.Header
	url    *url.URL
	body   string
}

// WithHeader sets a header of the request.
func WithHeader(name, value string) RequestOption {
	return func(r *request) {
		r.header.Set(name, value)
	}
}

// WithTenant sets the "AccountID" and "ProjectID" headers, which select the
// tenant of a VictoriaLogs or VictoriaTraces request.
func WithTenant(accountID, projectID int) RequestOption {
	return func(r *request) {
		r.header.Set("AccountID", strconv.Itoa(accountID))
		r.header.Set("ProjectID", strconv.Itoa(projectID))
	}
}

// WithParam adds a query parameter to the URL of the request, after the
// parameters the URL already has.
func WithParam(name, value string) RequestOption {
	return func(r *request) {
		if r.url.RawQuery != "" {
			r.url.RawQuery += "&"
		}
		r.url.RawQuery += url.QueryEscape(name) + "=" + url.QueryEscape(value)
	}
}

// WithBody sets the body of the request and its content type. No
// "Content-Type" header is sent if contentType is empty.
func WithBody(contentType, body string) RequestOption {
	return func(r *request) {
		r.body = body
		if contentType != "" {
			r.header.Set("Content-Type", contentType)
		} else {
			r.header.Del("Content-Type")
		}
	}
}

// Do sends a request and returns the status code and the body of the
// response. It fails the test if the request cannot be sent or the response
// cannot be read.
func Do(t TestingT, method, rawURL string, opts ...RequestOption) (status int, body string) {
	t.Helper()

	status, body, _ = do(t, method, rawURL, opts)

	return status, body
}

// Get sends a GET request and returns the body of the response. It fails the
// test unless the status code is 200.
func Get(t TestingT, rawURL string, opts ...RequestOption) string {
	t.Helper()

	body, _ := get(t, rawURL, opts)

	return body
}

// GetJSON is [Get] for a JSON response, which it decodes into v.
func GetJSON(t TestingT, rawURL string, v any, opts ...RequestOption) {
	t.Helper()

	body, sentURL := get(t, rawURL, opts)
	require.NoErrorf(t, json.Unmarshal([]byte(body), v), "decode the response of GET %s: %s", sentURL, body)
}

// get sends a GET request, fails the test unless the status code is 200, and
// returns the body of the response and the URL the request was sent to.
func get(t TestingT, rawURL string, opts []RequestOption) (body, sentURL string) {
	t.Helper()

	status, body, sentURL := do(t, http.MethodGet, rawURL, opts)
	require.Equalf(t, http.StatusOK, status, "GET %s: %s", sentURL, body)

	return body, sentURL
}

// do sends a request and returns the status code and the body of the
// response, and the URL the request was sent to, which has the parameters of
// the options.
func do(t TestingT, method, rawURL string, opts []RequestOption) (status int, body, sentURL string) {
	t.Helper()

	u, err := url.Parse(rawURL)
	require.NoError(t, err)
	r := request{header: http.Header{}, url: u}
	for _, opt := range opts {
		opt(&r)
	}

	sentURL = u.String()

	ctx, cancel := context.WithTimeout(context.Background(), timeouts.request)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, method, sentURL, strings.NewReader(r.body))
	require.NoError(t, err)
	req.Header = r.header

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	require.NoErrorf(t, err, "read the response of %s %s", method, sentURL)

	return resp.StatusCode, string(respBody), sentURL
}
