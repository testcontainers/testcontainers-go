package vmauth_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmauth"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/vmsingle"
	"github.com/testcontainers/testcontainers-go/network"
)

func ExampleRun() {
	// runVMAuthContainer {
	ctx := context.Background()

	// No backend runs at http://vmsingle:8428 here: vmauth starts without it,
	// and connects to a backend only when it proxies a request.
	vmauthContainer, err := vmauth.Run(ctx, "victoriametrics/vmauth:v1.158.0",
		vmauth.WithUser("alice", "secret", "http://vmsingle:8428"),
		vmauth.WithBearerToken("my-token", "http://vmsingle:8428"),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmauthContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}
	// }

	state, err := vmauthContainer.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// Output:
	// true
}

func ExampleRun_withVMSingle() {
	// proxyToVMSingle {
	ctx := context.Background()

	nw, err := network.New(ctx)
	if err != nil {
		log.Printf("failed to create network: %s", err)
		return
	}
	defer func() {
		if err := nw.Remove(context.Background()); err != nil {
			log.Printf("failed to remove network: %s", err)
		}
	}()

	// The backend is reachable by vmauth at http://vmsingle:8428.
	vmContainer, err := vmsingle.Run(ctx, "victoriametrics/victoria-metrics:v1.158.0",
		network.WithNetwork([]string{"vmsingle"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmsingle container: %s", err)
		return
	}

	vmauthContainer, err := vmauth.Run(ctx, "victoriametrics/vmauth:v1.158.0",
		vmauth.WithUser("alice", "secret", "http://vmsingle:8428"),
		network.WithNetwork([]string{"vmauth"}, nw),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(vmauthContainer); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start vmauth container: %s", err)
		return
	}

	endpoint, err := vmauthContainer.HTTPEndpoint(ctx)
	if err != nil {
		log.Printf("failed to get HTTP endpoint: %s", err)
		return
	}

	// Ingest a sample through vmauth, without and with credentials: vmauth
	// rejects the first request, and proxies the second one to the backend.
	for _, withAuth := range []bool{false, true} {
		data := strings.NewReader("temperature{city=\"paris\"} 21.5\n")

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/api/v1/import/prometheus", data)
		if err != nil {
			log.Printf("failed to create import request: %s", err)
			return
		}

		if withAuth {
			req.SetBasicAuth("alice", "secret")
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			log.Printf("failed to import data: %s", err)
			return
		}
		resp.Body.Close()

		fmt.Println(resp.StatusCode)
	}
	// }

	// Output:
	// 401
	// 204
}
