package vmtest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmalert"
	"github.com/testcontainers/testcontainers-go/network"
)

// VMAlertURL is the URL of the vmalert container started by [RunVMAlert], as
// the other containers of its network reach it.
const VMAlertURL = "http://vmalert:8880"

const (
	vmalertImage = "victoriametrics/vmalert:v1.158.0"

	// vmalertGroup is the name of the rule group of the vmalert container.
	vmalertGroup = "tc-proxy-group"
)

// RunVMAlert starts a vmalert container on nw, with the network alias
// "vmalert" and one rule group, and terminates it when the test ends. The
// datasource of the container does not exist: vmalert lists its rules anyway.
func RunVMAlert(tb testing.TB, nw *testcontainers.DockerNetwork) {
	tb.Helper()

	rules := "groups:\n" +
		"  - name: " + vmalertGroup + "\n" +
		"    rules:\n" +
		"      - alert: AlwaysFiring\n" +
		"        expr: vector(1) > 0\n"

	ctr, err := vmalert.Run(context.Background(), vmalertImage,
		network.WithNetwork([]string{"vmalert"}, nw),
		vmalert.WithDatasourceURL("http://datasource:8428"),
		vmalert.WithRules(strings.NewReader(rules)),
		testcontainers.WithCmdArgs("-notifier.blackhole"),
	)
	testcontainers.CleanupContainer(tb, ctr)
	require.NoError(tb, err)
}

// RequireVMAlertProxied fails the test unless the component at endpoint
// forwards rulesPath, e.g. "/select/vmalert/api/v1/rules", to the vmalert
// container started by [RunVMAlert]: the response must list the rule group of
// that container.
func RequireVMAlertProxied(t TestingT, endpoint, rulesPath string) {
	t.Helper()

	body := Get(t, endpoint+rulesPath)
	require.Contains(t, body, `"`+vmalertGroup+`"`)
}
