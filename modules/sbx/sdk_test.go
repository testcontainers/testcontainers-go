//go:build !windows

package sbx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	sandbox "github.com/docker/sandbox-sdk/go"
)

func TestLocalSDKLifecycle(t *testing.T) {
	for _, scenario := range []string{"success", "publish failure", "create failure", "delete retry", "legacy daemon", "no delete", "readiness failure"} {
		t.Run(scenario, func(t *testing.T) {
			var deletes atomic.Int32
			opts := options{kits: []string{"example/tools:v1", "oci://docker.io/example/extra:latest"}}
			client := testLocalClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /v0/features":
					if scenario == "no delete" {
						fmt.Fprint(w, `{"etag":"v1","actions":{"sandbox.list":{"served":true},"sandbox.create":{"served":true,"inputs":["storage.host_path"]},"sandbox.get":{"served":true}}}`)
						return
					}
					if scenario == "legacy daemon" {
						fmt.Fprint(w, `{"etag":"v1","actions":{}}`)
						return
					}
					fmt.Fprint(w, `{"etag":"v1","actions":{"sandbox.list":{"served":true},"sandbox.create":{"served":true,"inputs":["storage.host_path"]},"sandbox.get":{"served":true},"sandbox.delete":{"served":true},"port.list":{"served":true}}}`)
				case "POST /v0/sandboxes":
					if scenario == "create failure" {
						http.Error(w, "invalid", http.StatusBadRequest)
						return
					}
					var body struct {
						Name    string `json:"display_name"`
						Kits    []struct{ Ref string }
						Storage []struct {
							Role   string
							Source struct {
								Path string `json:"host_path"`
							}
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
						body.Name != "demo" ||
						len(body.Kits) != 4 || body.Kits[2].Ref != opts.kits[0] || body.Kits[3].Ref != opts.kits[1] || body.Kits[0].Ref != baseImage || body.Kits[1].Ref != dockerTCPKit ||
						len(body.Storage) != 1 || body.Storage[0].Role != "workspace" || body.Storage[0].Source.Path != "/work" {
						t.Errorf("unexpected create request %+v: %v", body, err)
					}
					w.Header().Set("Location", "/v0/sandboxes/owned")
					w.WriteHeader(http.StatusCreated)
					fmt.Fprint(w, `{"id":"owned","status":"running","etag":"e1","display_name":"demo"}`)
				case "GET /v0/sandboxes/owned":
					if scenario == "readiness failure" {
						http.Error(w, "failed", http.StatusForbidden)
						return
					}
					fmt.Fprint(w, `{"id":"owned","status":"running","etag":"e1","display_name":"demo"}`)
				case "DELETE /v0/sandboxes/owned":
					if r.URL.Query().Get("force") != "true" || r.Header.Get("If-Match") != "" {
						t.Error("expected unconditional forced delete")
					}
					if deletes.Add(1) == 1 && (scenario == "delete retry" || scenario == "readiness failure") {
						http.Error(w, "denied", http.StatusForbidden)
						return
					}
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			var calls []string
			p := Provider{run: func(_ context.Context, args ...string) ([]byte, error) {
				calls = append(calls, strings.Join(args, " "))
				if scenario == "publish failure" {
					return nil, errors.New("publish failed")
				}
				return nil, nil
			}}
			err := p.createLocal(t.Context(), client, configuration{workspace: "/work"}, opts, "demo", 12345)
			switch scenario {
			case "legacy daemon", "no delete":
				if err != nil || len(calls) != 2 || !strings.Contains(calls[0], "--kit example/tools:v1 --kit oci://docker.io/example/extra:latest") || calls[1] != "run --detach --name demo" {
					t.Fatalf("fallback calls %v: %v", calls, err)
				}
				return
			case "readiness failure":
				if err == nil || len(calls) != 0 || p.ownedSDK == nil || p.ownedSDK.id != "owned" {
					t.Fatalf("missing accepted ID: %v", err)
				}
				if err := p.cleanupAfterFailure(); err == nil {
					t.Fatal("expected delete failure")
				}
				if err := p.cleanupResources(t.Context()); err != nil || deletes.Load() != 2 {
					t.Fatalf("cleanup retry: %v", err)
				}
				return
			case "create failure":
				if err == nil || len(calls) != 0 || p.name != "" {
					t.Fatalf("unexpected fallback or ownership %v: %v", calls, err)
				}
				return
			case "publish failure":
				if err == nil || !strings.Contains(err.Error(), "publish failed") {
					t.Fatalf("publish error: %v", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(calls) != 1 || calls[0] != "ports demo --publish 127.0.0.1:12345:2375/tcp --format json" {
				t.Fatalf("CLI calls %v", calls)
			}
			if p.portsSDK == nil {
				t.Fatal("missing SDK port reader")
			}
			var expected int32 = 1
			if scenario == "delete retry" {
				if err := p.cleanupResources(t.Context()); err == nil || p.name != "demo" {
					t.Fatalf("lost ownership after failed delete: %v", err)
				}
				expected++
			}
			for range 2 {
				if err := p.cleanupResources(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if deletes.Load() != expected {
				t.Fatalf("delete requests %d", deletes.Load())
			}
		})
	}
}

func TestSDKFeatureDiscoveryFallback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "connection failure"},
		{name: "non-2xx response", status: http.StatusNotFound, body: `{}`},
		{name: "malformed response", status: http.StatusOK, body: `{`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var featureRequests atomic.Int32
			socket := testDaemonSocket(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v0/features" {
					t.Errorf("unexpected SDK request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				featureRequests.Add(1)
				if tc.status == 0 {
					conn, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						t.Errorf("drop feature discovery connection: %v", err)
						return
					}
					_ = conn.Close()
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			client, err := sandbox.NewLocalClient(sandbox.WithLocalSocketPath(socket),
				sandbox.WithClientRetryPolicy(sandbox.RetryPolicy{MaxAttempts: 1}))
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			p := Provider{run: func(_ context.Context, args ...string) ([]byte, error) {
				calls = append(calls, strings.Join(args, " "))
				return nil, nil
			}}
			if err := p.createLocal(t.Context(), client, configuration{workspace: "/work"}, options{}, "demo", 12345); err != nil {
				t.Fatal(err)
			}
			if featureRequests.Load() == 0 {
				t.Fatal("expected an SDK feature discovery request")
			}
			if p.name != "demo" || p.ownedSDK != nil {
				t.Fatalf("expected CLI ownership of demo, got name %q and SDK ownership %t", p.name, p.ownedSDK != nil)
			}
			if err := p.cleanupResources(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := []string{
				"create --name demo --kit " + dockerTCPKit + " --publish 127.0.0.1:12345:2375/tcp " + baseImage + " /work",
				"run --detach --name demo",
				"rm --force demo",
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("CLI calls %q, want %q", calls, want)
			}
		})
	}
}

func testDaemonSocket(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.Listener.Close()
	// Keep the socket path below the macOS Unix socket length limit.
	dir, err := os.MkdirTemp("/tmp", "tc-sbx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return socket
}

func testLocalClient(t *testing.T, handler http.HandlerFunc) *sandbox.Client {
	t.Helper()
	client, err := sandbox.NewLocalClient(sandbox.WithLocalSocketPath(testDaemonSocket(t, handler)))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestSDKPortDiscovery(t *testing.T) {
	const first = `{"ports":[{"number":2375,"bindings":[{"protocol":"tcp6","host_ip":"::1","host_port":12345},{"protocol":"tcp","host_ip":"127.0.0.1","host_port":12345}]}],"next_page_cursor":"next"}`
	for _, tc := range []struct {
		name, second, wantErr string
		fallback              bool
	}{
		{"multi-binding", `{"ports":[]}`, "", false},
		{"conflict on second page", `{"ports":[{"number":80,"bindings":[{"protocol":"tcp4","host_ip":"127.0.0.1","host_port":12345}]}]}`, "conflicting", false},
		{"missing host IP", `{"ports":[{"number":80,"bindings":[{"protocol":"tcp","host_port":12345}]}]}`, "", true},
		{"missing host port", `{"ports":[{"number":80,"bindings":[{"protocol":"tcp","host_ip":"127.0.0.1"}]}]}`, "", true},
		{"broken page", `invalid`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pages atomic.Int32
			client := testLocalClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v0/features":
					fmt.Fprint(w, `{"etag":"v1","actions":{"sandbox.get":{"served":true},"port.list":{"served":true}}}`)
				case "/v0/sandboxes/owned":
					fmt.Fprint(w, `{"id":"owned","status":"running","etag":"e1"}`)
				case "/v0/sandboxes/owned/ports":
					pages.Add(1)
					if r.URL.Query().Get("page_cursor") == "next" {
						fmt.Fprint(w, tc.second)
					} else {
						fmt.Fprint(w, first)
					}
				default:
					t.Errorf("unexpected request %s", r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			box, err := client.Sandboxes.Get(t.Context(), "owned")
			if err != nil {
				t.Fatal(err)
			}
			called := false
			runtime := sandboxRuntime{name: "demo", portsSDK: sdkPorts(box), run: func(_ context.Context, args ...string) ([]byte, error) {
				called = true
				if strings.Join(args, " ") != "ports demo --format json" {
					t.Fatalf("unexpected CLI arguments %v", args)
				}
				return []byte(`[{"host_ip":"127.0.0.1","host_port":12345,"sandbox_port":2375,"protocol":"tcp4"}]`), nil
			}}
			endpoint, err := runtime.discoverDockerURL(t.Context(), 12345)
			if called != tc.fallback || pages.Load() != 2 {
				t.Fatalf("CLI used %v, SDK pages %d, error %v", called, pages.Load(), err)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected %q, got %v", tc.wantErr, err)
				}
			} else if err != nil || endpoint.Host != "127.0.0.1:12345" {
				t.Fatalf("endpoint %v, error %v", endpoint, err)
			}
		})
	}
}

func TestVerifyUnpublishByProtocol(t *testing.T) {
	for _, protocol := range []string{"tcp4", "udp4"} {
		t.Run(protocol, func(t *testing.T) {
			want := portPublication{HostIP: "127.0.0.1", HostPort: 8080, SandboxPort: 8080, Protocol: protocol}
			var calls []string
			m := portManager{runtime: sandboxRuntime{name: "demo", portsSDK: func(context.Context) ([]portPublication, bool, error) {
				calls = append(calls, "sdk")
				return []portPublication{want}, true, nil
			}, run: func(_ context.Context, args ...string) ([]byte, error) {
				calls = append(calls, args[2])
				return []byte("[]"), nil
			}}}
			err := m.unpublish(t.Context(), want)
			if protocol == "tcp4" {
				if err == nil || !strings.Contains(err.Error(), "remains published") || strings.Join(calls, " ") != "--unpublish sdk" {
					t.Fatalf("TCP calls %v, error %v", calls, err)
				}
			} else if err != nil || strings.Join(calls, " ") != "--unpublish --format" {
				t.Fatalf("UDP calls %v, error %v", calls, err)
			}
		})
	}
}

func TestNamedDaemon(t *testing.T) {
	socket := testDaemonSocket(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/features" {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"etag":"named","actions":{}}`)
	})
	response := fmt.Sprintf(`{"status":"running","socket":%q}`, socket)
	p := Provider{run: func(_ context.Context, args ...string) ([]byte, error) {
		if strings.Join(args, " ") != "daemon status --format json" {
			t.Fatalf("unexpected command %v", args)
		}
		return []byte(response), nil
	}}
	client, err := p.localClient(t.Context(), "tc-tests")
	if err != nil {
		t.Fatal(err)
	}
	features, err := client.Features.Get(t.Context())
	if err != nil || features.ETag != "named" {
		t.Fatalf("named daemon features %v: %v", features, err)
	}
	for _, invalid := range []string{"bad JSON", `{"status":"running"}`, `{"status":"stopped","socket":"/tmp/inactive"}`} {
		response = invalid
		if _, err := p.localClient(t.Context(), "tc-tests"); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
}

func TestAdoptCLISandbox(t *testing.T) {
	for _, tc := range []struct {
		name, id, display string
		adopt             bool
	}{
		{"matching", "owned", "demo", true},
		{"different ID", "other", "demo", false},
		{"different name", "owned", "other", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deleted atomic.Bool
			socket := testDaemonSocket(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /v0/features":
					fmt.Fprint(w, `{"etag":"v1","actions":{"sandbox.get":{"served":true},"sandbox.delete":{"served":true},"port.list":{"served":true}}}`)
				case "GET /v0/sandboxes/owned":
					fmt.Fprintf(w, `{"id":%q,"display_name":%q,"status":"running","etag":"e1"}`, tc.id, tc.display)
				case "DELETE /v0/sandboxes/owned":
					deleted.Store(true)
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			var calls []string
			p := Provider{run: func(_ context.Context, args ...string) ([]byte, error) {
				calls = append(calls, args[0])
				switch args[0] {
				case "daemon":
					return fmt.Appendf(nil, `{"status":"running","socket":%q}`, socket), nil
				case "inspect":
					return []byte(`{"id":"owned","name":"demo"}`), nil
				}
				return nil, nil
			}}
			cfg := configuration{binary: "sbx", appName: "tc-tests", workspace: "/work"}
			if err := p.create(t.Context(), cfg, options{kits: []string{"./local"}}, "demo", 12345); err != nil {
				t.Fatal(err)
			}
			if (p.ownedSDK != nil) != tc.adopt || (p.portsSDK != nil) != tc.adopt {
				t.Fatal("unexpected SDK ownership")
			}
			if err := p.cleanupResources(t.Context()); err != nil {
				t.Fatal(err)
			}
			expected := "create run daemon inspect"
			if !tc.adopt {
				expected += " rm"
			}
			if deleted.Load() != tc.adopt || strings.Join(calls, " ") != expected {
				t.Fatalf("calls %v, SDK deletion %v", calls, deleted.Load())
			}
		})
	}
}

func TestSDKKitSources(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("example/local", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ref string
		sdk bool
	}{
		{"example/tools:latest", true},
		{"oci://example/local", true},
		{"registry.example.com:5000/org/tools:v1", true},
		{"example/local", false},
		{"./relative", false},
		{"org/tools.zip", false},
		{"git+https://example.com/tools.git", false},
		{"git+ssh://git@example.com/org/tools", false},
	} {
		opts := options{kits: []string{"example/tools:v2", tc.ref}}
		if opts.sdkKits() != tc.sdk {
			t.Errorf("unexpected kit selection for %q", tc.ref)
		}
	}
	if (options{kits: []string{"example/tools"}, kitArgs: map[string]string{"tools.mode": "test"}}).sdkKits() {
		t.Error("kit arguments require CLI resolution")
	}
}

func TestAmbiguousSDKCreation(t *testing.T) {
	var token atomic.Value
	var lookups, deletes atomic.Int32
	client := testLocalClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/features":
			fmt.Fprint(w, `{"etag":"v1","actions":{"sandbox.create":{"served":true,"inputs":["storage.host_path"]},"sandbox.list":{"served":true},"sandbox.get":{"served":true},"sandbox.delete":{"served":true}}}`)
		case "POST /v0/sandboxes":
			var body struct{ Labels map[string]string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Labels[ownershipLabel] == "" {
				t.Errorf("missing ownership label: %v", err)
			}
			token.Store(body.Labels[ownershipLabel])
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, "{")
		case "GET /v0/sandboxes":
			if lookups.Add(1) == 1 {
				fmt.Fprint(w, `{"sandboxes":[]}`)
				return
			}
			fmt.Fprint(w, `{"sandboxes":[{"id":"candidate","display_name":"demo"}]}`)
		case "GET /v0/sandboxes/candidate":
			label := "someone-else"
			if lookups.Load() > 2 {
				label = token.Load().(string)
			}
			fmt.Fprintf(w, `{"id":"candidate","display_name":"demo","labels":{%q:%q}}`, ownershipLabel, label)
		case "DELETE /v0/sandboxes/candidate":
			deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	var p Provider
	if err := p.createLocal(t.Context(), client, configuration{workspace: "/work"}, options{}, "demo", 12345); err == nil {
		t.Fatal("expected a malformed create response")
	}
	for range 2 {
		if err := p.cleanupResources(t.Context()); err == nil || deletes.Load() != 0 {
			t.Fatalf("unverified sandbox cleanup: %v", err)
		}
	}
	if err := p.cleanupResources(t.Context()); err != nil || deletes.Load() != 1 {
		t.Fatalf("verified sandbox cleanup: %v", err)
	}
}

func TestSDKPortReadFailure(t *testing.T) {
	sdkErr := errors.New("SDK unavailable")
	cliErr := errors.New("CLI unavailable")
	calls := 0
	runtime := sandboxRuntime{name: "demo", portsSDK: func(context.Context) ([]portPublication, bool, error) {
		return nil, false, sdkErr
	}, run: func(context.Context, ...string) ([]byte, error) {
		calls++
		return nil, cliErr
	}}
	if _, err := runtime.listPublished(t.Context(), true); !errors.Is(err, sdkErr) || !errors.Is(err, cliErr) {
		t.Fatalf("missing verification errors: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := runtime.listPublished(ctx, true); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("unexpected CLI fallback after cancellation: calls=%d err=%v", calls, err)
	}
}
