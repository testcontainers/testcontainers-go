//go:build !windows

package sbx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	sandbox "github.com/docker/sandbox-sdk/go"
)

func TestSDKDefaultSecretBinding(t *testing.T) {
	const (
		featureRequest = "GET /v0/features"
		previewRequest = "POST /v0/kits/resolve"
		secretRequest  = "GET /v0/secrets"
		createRequest  = "POST /v0/sandboxes"
		waitRequest    = "GET /v0/sandboxes/owned"
	)
	for _, tc := range []struct {
		name     string
		binding  bool
		failPath string
		secretID string
		want     []string
	}{
		{name: "preview failure", binding: true, failPath: "/v0/kits/resolve", want: []string{featureRequest, previewRequest}},
		{name: "secret lookup failure", binding: true, failPath: "/v0/secrets", want: []string{featureRequest, previewRequest, secretRequest}},
		{name: "default found", binding: true, secretID: "default-github", want: []string{featureRequest, previewRequest, secretRequest, createRequest, waitRequest}},
		{name: "no default", binding: true, want: []string{featureRequest, previewRequest, secretRequest, createRequest, waitRequest}},
		{name: "unsupported", want: []string{featureRequest, createRequest, waitRequest}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			features := `{"etag":"v1","actions":{"sandbox.create":{"served":true,"inputs":["storage.host_path"]},"sandbox.list":{"served":true},"sandbox.get":{"served":true},"sandbox.delete":{"served":true}}}`
			if tc.binding {
				features = `{"etag":"v1","actions":{"sandbox.create":{"served":true,"inputs":["storage.host_path","bindings.credentials"]},"sandbox.list":{"served":true},"sandbox.get":{"served":true},"sandbox.delete":{"served":true},"kit.resolve":{"served":true},"secret.list":{"served":true}}}`
			}
			var mu sync.Mutex
			var requests []string
			client := testLocalClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				request := r.Method + " " + r.URL.Path
				mu.Lock()
				requests = append(requests, request)
				mu.Unlock()
				if r.URL.Path == tc.failPath {
					http.Error(w, "preflight failed", http.StatusInternalServerError)
					return
				}
				switch request {
				case featureRequest:
					fmt.Fprint(w, features)
				case previewRequest:
					fmt.Fprint(w, `{"capabilities":[{"support":"needs_binding","instance":{"service":"github"},"binding":{"kind":"secret","service_type":"github","accepted_secret_types":["token"]}}]}`)
				case secretRequest:
					if tc.secretID == "" {
						fmt.Fprint(w, `{"secrets":[]}`)
						return
					}
					fmt.Fprintf(w, `{"secrets":[{"id":%q,"type":"token","service_type":"github"}]}`, tc.secretID)
				case createRequest:
					var body struct {
						Bindings struct {
							Credentials []struct {
								Service  string `json:"service"`
								SecretID string `json:"secret_id"`
							} `json:"credentials"`
						} `json:"bindings"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode create request: %v", err)
					}
					credentials := body.Bindings.Credentials
					if tc.secretID == "" && len(credentials) != 0 ||
						tc.secretID != "" && (len(credentials) != 1 || credentials[0].Service != "github" || credentials[0].SecretID != tc.secretID) {
						t.Errorf("unexpected credentials %+v", credentials)
					}
					w.WriteHeader(http.StatusCreated)
					fmt.Fprint(w, `{"id":"owned","status":"running","display_name":"demo"}`)
				case waitRequest:
					fmt.Fprint(w, `{"id":"owned","status":"running","display_name":"demo"}`)
				default:
					http.NotFound(w, r)
				}
			})
			p := Provider{run: func(_ context.Context, args ...string) ([]byte, error) {
				if tc.failPath != "" || !slices.Equal(args, []string{"ports", "demo", "--publish", "127.0.0.1:12345:2375/tcp", "--format", "json"}) {
					t.Errorf("unexpected CLI call %v", args)
				}
				return nil, nil
			}}

			err := p.createLocal(t.Context(), client, configuration{workspace: "/work"}, options{}, "demo", 12345)
			if tc.failPath != "" {
				apiErr, ok := errors.AsType[*sandbox.Error](err)
				if !ok || apiErr.Path != tc.failPath || apiErr.StatusCode != http.StatusInternalServerError {
					t.Fatalf("expected preflight failure at %s, got %v", tc.failPath, err)
				}
				if p.name != "" || p.ownedSDK != nil {
					t.Error("recorded sandbox ownership after failed preflight")
				}
				if err := p.cleanupAfterFailure(); err != nil {
					t.Errorf("cleanup after failed preflight: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(requests, tc.want) {
				t.Errorf("requests = %v, want %v", requests, tc.want)
			}
		})
	}
}
