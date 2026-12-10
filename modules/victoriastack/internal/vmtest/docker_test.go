package vmtest_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmtest"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	victoriaLogsImage = "victoriametrics/victoria-logs:v1.55.0"
	victoriaLogsPort  = "9428/tcp"
)

// runVictoriaLogs starts a VictoriaLogs container, the component that the
// tests below talk to, and terminates it when the test ends.
func runVictoriaLogs(t *testing.T, opts ...testcontainers.ContainerCustomizer) testcontainers.Container {
	t.Helper()

	ctr, err := testcontainers.Run(context.Background(), victoriaLogsImage, append([]testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts(victoriaLogsPort),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/health").WithPort(victoriaLogsPort)),
	}, opts...)...)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	return ctr
}

func TestNewNetwork(t *testing.T) {
	var nw *testcontainers.DockerNetwork
	t.Run("created", func(t *testing.T) {
		nw = vmtest.NewNetwork(t)
		require.NotEmpty(t, nw.Name)
	})

	// The network was removed when the subtest that created it ended.
	require.NotNil(t, nw)
	require.ErrorContains(t, nw.Remove(context.Background()), "not found")
}

func TestContainerHelpers(t *testing.T) {
	ctr := runVictoriaLogs(t,
		testcontainers.WithCmd("-retentionPeriod=3d", "-loggerLevel=INFO"),
		testcontainers.WithFiles(testcontainers.ContainerFile{
			Reader:            strings.NewReader("groups: []\n"),
			ContainerFilePath: "/etc/vmtest/rules.yml",
			FileMode:          0o644,
		}),
	)

	endpoint := vmtest.PortEndpoint(t, ctr, victoriaLogsPort)
	require.Equal(t, "OK", vmtest.Get(t, endpoint+"/health"))
	require.Equal(t, map[string]string{"-loggerLevel": "INFO", "-retentionPeriod": "3d"}, vmtest.Flags(t, endpoint))

	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.PortEndpoint(ft, ctr, "9429/tcp")
	})
	require.Contains(t, msg, "9429/tcp")

	require.Equal(t, "groups: []\n", vmtest.ReadFile(t, ctr, "/etc/vmtest/rules.yml"))

	msg = failure(t, func(ft vmtest.TestingT) {
		vmtest.ReadFile(ft, ctr, "/etc/vmtest/missing.yml")
	})
	require.Contains(t, msg, "/etc/vmtest/missing.yml")
}

func TestRunVMAlert(t *testing.T) {
	nw := vmtest.NewNetwork(t)
	vmtest.RunVMAlert(t, nw)

	// VictoriaLogs forwards the requests for "/select/vmalert/" to the URL
	// of its "-vmalert.proxyURL" flag.
	ctr := runVictoriaLogs(t,
		network.WithNetwork([]string{"vlsingle"}, nw),
		testcontainers.WithCmd("-vmalert.proxyURL="+vmtest.VMAlertURL),
	)
	endpoint := vmtest.PortEndpoint(t, ctr, victoriaLogsPort)

	vmtest.RequireVMAlertProxied(t, endpoint, "/select/vmalert/api/v1/rules")

	// A response that does not come from the vmalert container.
	msg := failure(t, func(ft vmtest.TestingT) {
		vmtest.RequireVMAlertProxied(ft, endpoint, "/select/logsql/query?query=*")
	})
	require.Contains(t, msg, "tc-proxy-group")

	// A path that is not forwarded.
	failure(t, func(ft vmtest.TestingT) {
		vmtest.RequireVMAlertProxied(ft, endpoint, "/api/v1/rules")
	})
}
