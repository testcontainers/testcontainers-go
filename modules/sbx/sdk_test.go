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
	"strings"
	"sync/atomic"
	"testing"

	sandbox "github.com/docker/sandbox-sdk/go"
)

func TestLocalSDKLifecycle(t *testing.T) {
	for _, scenario := range []string{"success", "publish failure", "create failure", "delete retry", "legacy daemon"} {
		t.Run(scenario, func(t *testing.T) {
			var deletes atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /v0/features":
					if scenario == "legacy daemon" {
						fmt.Fprint(w, `{"etag":"v1","actions":{}}`)
						return
					}
					fmt.Fprint(w, `{"etag":"v1","actions":{"sandbox.create":{"served":true,"inputs":["storage.host_path"]},"sandbox.get":{"served":true},"sandbox.delete":{"served":true}}}`)
				case "POST /v0/sandboxes":
					if scenario == "create failure" {
						http.Error(w, "invalid", 400)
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
						len(body.Kits) != 2 || body.Kits[0].Ref != baseImage || body.Kits[1].Ref != dockerTCPKit ||
						len(body.Storage) != 1 || body.Storage[0].Role != "workspace" || body.Storage[0].Source.Path != "/work" {
						t.Errorf("unexpected create request %+v: %v", body, err)
					}
					w.Header().Set("Location", "/v0/sandboxes/owned")
					w.WriteHeader(http.StatusCreated)
					fmt.Fprint(w, `{"id":"owned","status":"running","etag":"e1","display_name":"demo"}`)
				case "GET /v0/sandboxes/owned":
					fmt.Fprint(w, `{"id":"owned","status":"running","etag":"e1","display_name":"demo"}`)
				case "DELETE /v0/sandboxes/owned":
					if r.URL.Query().Get("force") != "true" || r.Header.Get("If-Match") != "" {
						t.Error("expected unconditional forced delete")
					}
					if deletes.Add(1) == 1 && scenario == "delete retry" {
						http.Error(w, "denied", http.StatusForbidden)
						return
					}
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					w.WriteHeader(404)
				}
			}))
			server.Listener.Close()
			// Keep the socket path below the macOS Unix socket length limit.
			dir, err := os.MkdirTemp("/tmp", "tc-sbx-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			socket := filepath.Join(dir, "d.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			server.Listener = listener
			server.Start()
			defer server.Close()
			client, err := sandbox.NewLocalClient(sandbox.WithLocalSocketPath(socket))
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			p := Provider{run: func(_ context.Context, args ...string) ([]byte, error) {
				calls = append(calls, strings.Join(args, " "))
				if scenario == "publish failure" {
					return nil, errors.New("publish failed")
				}
				return nil, nil
			}}
			err = p.createLocal(t.Context(), client, configuration{workspace: "/work"}, "demo", 12345)
			switch scenario {
			case "legacy daemon":
				if err != nil || len(calls) != 2 || !strings.HasPrefix(calls[0], "create ") || calls[1] != "run --detach --name demo" {
					t.Fatalf("fallback calls %v: %v", calls, err)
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
