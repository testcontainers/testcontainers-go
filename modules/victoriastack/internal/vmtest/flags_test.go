package vmtest_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
)

// flagsPage is the "/flags" page of victoria-metrics v1.157.0 started with
//
//	-retentionPeriod=1 -dedup.minScrapeInterval=1m -loggerLevel=INFO
//	-search.disableCache
//	-influx.databaseNames="a,b",c -relabelConfig=
//	-pushmetrics.extraLabel=instance="a b" -pushmetrics.extraLabel=note="x=y"
const flagsPage = `-dedup.minScrapeInterval="1m0s"
-influx.databaseNames="\"a,b\",c"
-loggerLevel="INFO"
-pushmetrics.extraLabel="\"instance=\\\"a b\\\"\",\"note=\\\"x=y\\\"\""
-relabelConfig=""
-retentionPeriod="1"
-search.disableCache="true"
`

// serveFlags serves page as "/flags".
func serveFlags(t *testing.T, page string) string {
	t.Helper()

	return newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/flags" {
			http.Error(w, "unsupported path", http.StatusNotFound)
			return
		}

		fmt.Fprint(w, page)
	})
}

func TestFlags(t *testing.T) {
	endpoint := serveFlags(t, flagsPage)

	require.Equal(t, map[string]string{
		"-dedup.minScrapeInterval": "1m0s",
		"-influx.databaseNames":    `"a,b",c`,
		"-loggerLevel":             "INFO",
		"-pushmetrics.extraLabel":  `"instance=\"a b\"","note=\"x=y\""`,
		"-relabelConfig":           "",
		"-retentionPeriod":         "1",
		"-search.disableCache":     "true",
	}, vmtest.Flags(t, endpoint))
}

func TestFlags_none(t *testing.T) {
	// The page is empty if no flag is set.
	require.Empty(t, vmtest.Flags(t, serveFlags(t, "")))
}

func TestFlags_invalidPage(t *testing.T) {
	tests := []struct {
		name string
		page string
		want string
	}{
		{name: "no-value", page: "-retentionPeriod\n", want: `unexpected line on the /flags page: "-retentionPeriod"`},
		{name: "no-dash", page: "retentionPeriod=\"1\"\n", want: `unexpected line on the /flags page: "retentionPeriod=\"1\""`},
		{name: "unquoted-value", page: "-retentionPeriod=1\n", want: `unexpected value on the /flags page: "-retentionPeriod=1"`},
		{name: "unterminated-value", page: "-retentionPeriod=\"1\n", want: `unexpected value on the /flags page: "-retentionPeriod=\"1"`},
		{name: "html", page: "<html>404</html>\n", want: `unexpected line on the /flags page: "<html>404</html>"`},
		{name: "blank-line", page: "\n", want: `unexpected line on the /flags page: ""`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoint := serveFlags(t, flagsPage+tt.page)

			msg := failure(t, func(ft vmtest.TestingT) {
				vmtest.Flags(ft, endpoint)
			})
			require.Contains(t, msg, tt.want)
		})
	}
}
