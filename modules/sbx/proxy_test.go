package sbx

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

func TestProxyPreservesVersionQueryBodyAndDockerError(t *testing.T) {
	f := newFakeSandbox(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = w.Write([]byte("[]"))
		case "/events":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1.45/containers/demo/archive":
			if r.URL.RawQuery != "path=%2Ftmp%2Ffile&x=a%2Bb" {
				t.Errorf("query changed: %s", r.URL.RawQuery)
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != "tar-binary-\x00-data" {
				t.Errorf("body changed: %q", body)
			}
			w.Header().Set("X-Docker-Detail", "preserved")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"daemon error","unknown":{"field":42}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	runtime := f.runtime(t)
	runtime.dockerURL = u
	proxy, err := newDockerProxy(context.Background(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	client := &http.Client{Timeout: time.Second}
	req, err := http.NewRequest(http.MethodPut, "http://"+strings.TrimPrefix(proxy.Host(), "tcp://")+"/v1.45/containers/demo/archive?path=%2Ftmp%2Ffile&x=a%2Bb", strings.NewReader("tar-binary-\x00-data"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusConflict || resp.Header.Get("X-Docker-Detail") != "preserved" {
		t.Fatalf("response changed: %d %+v", resp.StatusCode, resp.Header)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil || string(payload["unknown"]) != `{"field":42}` {
		t.Fatalf("error body changed: %s (%v)", body, err)
	}
}

func TestProxyStreamsFirstLogChunkBeforeBackendFinishes(t *testing.T) {
	f := newFakeSandbox(t)
	finish := make(chan struct{})
	var finishOnce sync.Once
	closeFinish := func() { finishOnce.Do(func() { close(finish) }) }
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = w.Write([]byte("[]"))
		case "/events":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1.45/containers/demo/logs":
			w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
			_, _ = w.Write([]byte("first"))
			w.(http.Flusher).Flush()
			select {
			case <-finish:
				_, _ = w.Write([]byte("second"))
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	runtime := f.runtime(t)
	runtime.dockerURL = u
	proxy, err := newDockerProxy(context.Background(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeFinish()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get("http://" + strings.TrimPrefix(proxy.Host(), "tcp://") + "/v1.45/containers/demo/logs?follow=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	first := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, first); err != nil {
		t.Fatalf("proxy buffered first chunk: %v", err)
	}
	if string(first) != "first" {
		t.Fatalf("first chunk: %q", first)
	}
	closeFinish()
	second, err := io.ReadAll(resp.Body)
	if err != nil || string(second) != "second" {
		t.Fatalf("second chunk: %q, %v", second, err)
	}
}

func TestProxyCreatePublishesBeforeForwardingAndPreservesUnknownFields(t *testing.T) {
	f := newFakeSandbox(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = w.Write([]byte("[]"))
		case "/events":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1.45/containers/create":
			f.record("docker POST /containers/create")
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			var payload map[string]json.RawMessage
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Error(err)
			}
			if string(payload["FutureDockerField"]) != `{"some":"value"}` {
				t.Errorf("unknown create field lost: %s", body)
			}
			var host struct {
				PortBindings portBindings `json:"PortBindings"`
			}
			if err := json.Unmarshal(payload["HostConfig"], &host); err != nil {
				t.Error(err)
			}
			if host.PortBindings["80/tcp"][0].HostPort != "39136" {
				t.Errorf("binding not forwarded: %s", body)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"created-id","Warnings":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	runtime := f.runtime(t)
	runtime.dockerURL = u
	proxy, err := newDockerProxy(context.Background(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	client := &http.Client{Timeout: time.Second}
	requestBody := `{"Image":"nginx:alpine","FutureDockerField":{"some":"value"},"HostConfig":{"PortBindings":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"39136"}]}}}`
	resp, err := client.Post("http://"+strings.TrimPrefix(proxy.Host(), "tcp://")+"/v1.45/containers/create?name=demo", "application/json", strings.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(responseBody), `"Id":"created-id"`) {
		t.Fatalf("create response: %d %s", resp.StatusCode, responseBody)
	}
	steps := f.snapshot()
	publication, creation := -1, -1
	for i, step := range steps {
		if strings.Contains(step, "--publish 127.0.0.1:39136:39136/tcp4") {
			publication = i
		}
		if step == "docker POST /containers/create" {
			creation = i
		}
	}
	if publication < 0 || creation <= publication {
		t.Fatalf("Docker create preceded port reservation: %v", steps)
	}
}

func TestProxyCreateRejectsExistingContainerNameBeforePublishing(t *testing.T) {
	testProxyCreateForExistingContainer(t, "existing", http.StatusConflict)
}

func TestProxyCreateAllowsNameMatchingContainerIDPrefix(t *testing.T) {
	testProxyCreateForExistingContainer(t, "abcdef123456", http.StatusCreated)
}

func testProxyCreateForExistingContainer(t *testing.T, name string, wantStatus int) {
	t.Helper()
	f := newFakeSandbox(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = w.Write([]byte("[]"))
		case "/events":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/containers/existing/json", "/containers/abcdef123456/json":
			_, _ = w.Write([]byte(`{"Id":"abcdef1234567890","Name":"/existing","State":{"Running":true}}`))
		case "/v1.45/containers/create":
			f.record("docker POST /containers/create")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"created-id","Warnings":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	runtime := f.runtime(t)
	runtime.dockerURL = u
	proxy, err := newDockerProxy(context.Background(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})

	client := &http.Client{Timeout: time.Second}
	requestBody := `{"Image":"nginx:alpine","HostConfig":{"PortBindings":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"39137"}]}}}`
	resp, err := client.Post("http://"+strings.TrimPrefix(proxy.Host(), "tcp://")+"/v1.45/containers/create?name="+name, "application/json", strings.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantStatus {
		t.Fatalf("expected status %d, got %d %s", wantStatus, resp.StatusCode, responseBody)
	}
	if wantStatus == http.StatusCreated {
		return
	}
	if !strings.Contains(string(responseBody), "abcdef1234567890") {
		t.Fatalf("expected conflict message to reference existing container ID, got: %s", responseBody)
	}
	for _, step := range f.snapshot() {
		if strings.Contains(step, "--publish") || step == "docker POST /containers/create" {
			t.Fatalf("unexpected publish or create for existing container name: %v", f.snapshot())
		}
	}
}

func TestProxyCreateRejectsConcurrentDuplicateNameBeforePublishing(t *testing.T) {
	for _, blockInspection := range []bool{false, true} {
		name := "create pending"
		if blockInspection {
			name = "inspection pending"
		}
		t.Run(name, func(t *testing.T) {
			testProxyConcurrentDuplicateName(t, blockInspection)
		})
	}
}

func TestProxyPendingNameConflictCanBeReused(t *testing.T) {
	// Docker discovery and configuration are cached process-wide.
	if os.Getenv("TC_SBX_REUSE_CONFLICT_CHILD") != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProxyPendingNameConflictCanBeReused$", "-test.v")
		command.Env = append(os.Environ(), "TC_SBX_REUSE_CONFLICT_CHILD=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("isolated reuse check failed: %v\n%s", err, output)
		}
		return
	}

	f := newFakeSandbox(t)
	createStarted := make(chan struct{})
	createFinished := make(chan struct{})
	releaseCreate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCreate) }) }
	var lookups atomic.Int32
	var createdMu sync.Mutex
	created := false
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(r.URL.Path, "/v1.45") {
		case "/_ping":
			w.Header().Set("API-Version", "1.45")
			_, _ = w.Write([]byte("OK"))
		case "/info":
			_, _ = w.Write([]byte(`{}`))
		case "/containers/json":
			if r.URL.Query().Get("filters") != "" && lookups.Add(1) > 1 {
				<-createFinished
				_, _ = w.Write([]byte(`[{"Id":"abcdef0123456789","Names":["/reaper_session"],"Image":"testcontainers/ryuk:0.14.0","State":"running"}]`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		case "/events":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/networks":
			_, _ = w.Write([]byte(`[{"Name":"bridge","Id":"bridge-id"}]`))
		case "/images/testcontainers/ryuk:0.14.0/json":
			_, _ = w.Write([]byte(`{"Config":{}}`))
		case "/containers/reaper_session/json":
			createdMu.Lock()
			exists := created
			createdMu.Unlock()
			if !exists {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(`{"Id":"abcdef0123456789","Name":"/reaper_session","Config":{},"State":{"Status":"running","Running":true}}`))
		case "/containers/abcdef0123456789/json":
			_, _ = w.Write([]byte(`{"Id":"abcdef0123456789","Name":"/reaper_session","Config":{},"State":{"Status":"running","Running":true}}`))
		case "/containers/create":
			f.record("docker POST /containers/create")
			close(createStarted)
			<-releaseCreate
			createdMu.Lock()
			created = true
			createdMu.Unlock()
			close(createFinished)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"abcdef0123456789","Warnings":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	runtime := f.runtime(t)
	runtime.dockerURL = u
	proxy, err := newDockerProxy(context.Background(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DOCKER_HOST", proxy.Host())
	t.Setenv("DOCKER_API_VERSION", "1.45")
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("TESTCONTAINERS_PROVIDER", "docker")
	t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
	t.Setenv("TESTCONTAINERS_HUB_IMAGE_NAME_PREFIX", "")
	provider, err := testcontainers.NewDockerProvider()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })

	winnerStatus := make(chan int, 1)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Post("http://"+strings.TrimPrefix(proxy.Host(), "tcp://")+"/v1.45/containers/create?name=reaper_session", "application/json", strings.NewReader(`{"Image":"testcontainers/ryuk:0.14.0"}`))
		if err != nil {
			t.Errorf("winner create failed: %v", err)
			winnerStatus <- 0
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		winnerStatus <- resp.StatusCode
	}()
	select {
	case <-createStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the winning create")
	}
	time.AfterFunc(100*time.Millisecond, release)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	container, err := provider.ReuseOrCreateContainer(ctx, testcontainers.ContainerRequest{
		Name: "reaper_session", Image: "testcontainers/ryuk:0.14.0", ExposedPorts: []string{"8080/tcp"},
	})
	if err != nil {
		t.Fatalf("pending name conflict should wait for the winner: %v", err)
	}
	if container.GetContainerID() != "abcdef0123456789" || lookups.Load() < 2 {
		t.Fatalf("did not reuse the winning container: id=%q lookups=%d", container.GetContainerID(), lookups.Load())
	}
	if status := <-winnerStatus; status != http.StatusCreated {
		t.Fatalf("winner create: expected 201 Created, got %d", status)
	}
}

func TestProxyPendingNameRetriesAfterFailedCreate(t *testing.T) {
	f := newFakeSandbox(t)
	createStarted := make(chan struct{})
	releaseCreate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCreate) }) }
	var creates atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(r.URL.Path, "/v1.45") {
		case "/containers/json":
			_, _ = w.Write([]byte("[]"))
		case "/events":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/networks":
			_, _ = w.Write([]byte(`[{"Name":"bridge","Id":"bridge-id"}]`))
		case "/images/testcontainers/ryuk:0.14.0/json":
			_, _ = w.Write([]byte(`{"Config":{}}`))
		case "/containers/create":
			f.record("docker POST /containers/create")
			if creates.Add(1) == 1 {
				close(createStarted)
				<-releaseCreate
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"create failed"}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"retry-id","Warnings":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	runtime := f.runtime(t)
	runtime.dockerURL = u
	proxy, err := newDockerProxy(context.Background(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)

	client := &http.Client{Timeout: 5 * time.Second}
	createURL := "http://" + strings.TrimPrefix(proxy.Host(), "tcp://") + "/v1.45/containers/create?name=retry_session"
	requestBody := `{"Image":"testcontainers/ryuk:0.14.0"}`

	firstStatus := make(chan int, 1)
	go func() {
		resp, err := client.Post(createURL, "application/json", strings.NewReader(requestBody))
		if err != nil {
			t.Errorf("first create failed: %v", err)
			firstStatus <- 0
			return
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		firstStatus <- resp.StatusCode
	}()
	select {
	case <-createStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the first create to reach Docker")
	}

	// The second request must wait for the first one instead of returning a
	// conflict for a container which may never be created.
	secondStatus := make(chan int, 1)
	go func() {
		resp, err := client.Post(createURL, "application/json", strings.NewReader(requestBody))
		if err != nil {
			t.Errorf("second create failed: %v", err)
			secondStatus <- 0
			return
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		secondStatus <- resp.StatusCode
	}()
	select {
	case status := <-secondStatus:
		t.Fatalf("second create returned %d before the first one finished", status)
	case <-time.After(100 * time.Millisecond):
	}

	release()
	if status := <-firstStatus; status != http.StatusInternalServerError {
		t.Fatalf("first create: expected 500, got %d", status)
	}
	if status := <-secondStatus; status != http.StatusCreated {
		t.Fatalf("second create: expected 201 after the first failed, got %d", status)
	}
	if got := creates.Load(); got != 2 {
		t.Fatalf("expected Docker to see two create attempts, got %d", got)
	}
}

func testProxyConcurrentDuplicateName(t *testing.T, blockInspection bool) {
	t.Helper()
	f := newFakeSandbox(t)
	createStarted := make(chan struct{})
	releaseCreate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCreate) }) }
	var inspectionCount atomic.Int32
	var createdMu sync.Mutex
	created := false

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = w.Write([]byte("[]"))
		case "/events":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/containers/reaper_session/json":
			if blockInspection && inspectionCount.Add(1) == 1 {
				close(createStarted)
				<-releaseCreate
			}
			createdMu.Lock()
			exists := created
			createdMu.Unlock()
			if exists {
				_, _ = w.Write([]byte(`{"Id":"reaper-id","Name":"/reaper_session","State":{"Running":false}}`))
				return
			}
			http.NotFound(w, r)
		case "/v1.45/containers/create":
			f.record("docker POST /containers/create")
			if !blockInspection {
				close(createStarted)
				<-releaseCreate
			}
			createdMu.Lock()
			created = true
			createdMu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"reaper-id","Warnings":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	runtime := f.runtime(t)
	runtime.dockerURL = u
	proxy, err := newDockerProxy(context.Background(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})

	t.Cleanup(release)
	client := &http.Client{Timeout: 5 * time.Second}
	createURL := "http://" + strings.TrimPrefix(proxy.Host(), "tcp://") + "/v1.45/containers/create?name=reaper_session"
	requestBody := `{"Image":"testcontainers/ryuk:0.14.0","HostConfig":{"PortBindings":{"8080/tcp":[{"HostIp":"127.0.0.1","HostPort":"0"}]}}}`

	// Start the winning create and wait until it reaches Docker.
	winnerStatus := make(chan int, 1)
	go func() {
		resp, err := client.Post(createURL, "application/json", strings.NewReader(requestBody))
		if err != nil {
			t.Errorf("winner create failed: %v", err)
			winnerStatus <- 0
			return
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		winnerStatus <- resp.StatusCode
	}()

	select {
	case <-createStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first create to reach Docker")
	}

	// Launch concurrent duplicate creates while the winner is still in flight.
	const duplicates = 7
	var wg sync.WaitGroup
	var completed atomic.Int32
	statuses := make([]int, duplicates)
	for i := range duplicates {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp, err := client.Post(createURL, "application/json", strings.NewReader(requestBody))
			if err != nil {
				t.Errorf("duplicate create %d failed: %v", idx, err)
				return
			}
			_, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			statuses[idx] = resp.StatusCode
			completed.Add(1)
		}(i)
	}

	// Duplicates wait for the winner instead of racing it, so none of them may
	// return while the winner is still blocked in Docker.
	time.Sleep(100 * time.Millisecond)
	if got := completed.Load(); got != 0 {
		t.Fatalf("%d duplicate creates returned before the winner finished", got)
	}

	release()
	if status := <-winnerStatus; status != http.StatusCreated {
		t.Fatalf("winner create: expected 201 Created, got %d", status)
	}
	wg.Wait()
	for i, status := range statuses {
		if status != http.StatusConflict {
			t.Fatalf("duplicate create %d: expected 409 Conflict, got %d", i, status)
		}
	}

	publishCount, unpublishCount, createCount := 0, 0, 0
	for _, step := range f.snapshot() {
		if strings.Contains(step, "--publish") {
			publishCount++
		}
		if strings.Contains(step, "--unpublish") {
			unpublishCount++
		}
		if step == "docker POST /containers/create" {
			createCount++
		}
	}
	if publishCount != 1 || unpublishCount != 0 || createCount != 1 {
		t.Fatalf("expected 1 publish, 0 unpublish, 1 create; got publish=%d unpublish=%d create=%d (steps=%v)",
			publishCount, unpublishCount, createCount, f.snapshot())
	}
}
