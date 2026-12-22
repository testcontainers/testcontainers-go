package sbx

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/distribution/reference"
	sandbox "github.com/docker/sandbox-sdk/go"
)

func (p *Provider) create(ctx context.Context, cfg configuration, opts options, name string, hostPort int) error {
	// The CLI resolves custom kit sources and shared kit arguments.
	if cfg.binary != "sbx" || !opts.sdkKits() {
		return p.createCLI(ctx, cfg, opts, name, hostPort)
	}
	client, err := p.localClient(ctx, cfg.appName)
	if err != nil {
		return p.createCLI(ctx, cfg, opts, name, hostPort)
	}
	return p.createLocal(ctx, client, cfg, opts, name, hostPort)
}

// The configured runner already supplies --app-name. Ask the CLI for the
// actual socket, including any platform-specific short path or named pipe.
func (p *Provider) localClient(ctx context.Context, appName string) (*sandbox.Client, error) {
	if appName == "" {
		return sandbox.NewLocalClient()
	}
	data, err := p.run(ctx, "daemon", "status", "--format", "json")
	if err != nil {
		return nil, err
	}
	var daemon struct {
		Status string `json:"status"`
		Socket string `json:"socket"`
	}
	if err := json.Unmarshal(data, &daemon); err != nil {
		return nil, err
	}
	if daemon.Status != "running" || daemon.Socket == "" {
		return nil, fmt.Errorf("no running sbx daemon for namespace %q", appName)
	}
	return sandbox.NewLocalClient(sandbox.WithLocalSocketPath(daemon.Socket))
}

func (p *Provider) createLocal(ctx context.Context, client *sandbox.Client, cfg configuration, opts options, name string, hostPort int) error {
	// The CLI can start a stopped daemon and work with older deployments.
	// Only fall back before issuing any mutating request.
	features, err := client.Features.Get(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	action := features.Actions["sandbox.create"]
	if err != nil || !action.Served || !slices.Contains(action.Inputs, "storage.host_path") ||
		!features.Actions["sandbox.get"].Served || !features.Actions["sandbox.list"].Served || !features.Actions["sandbox.delete"].Served {
		return p.createCLI(ctx, cfg, opts, name, hostPort)
	}
	token := rand.Text()
	specOptions := []sandbox.SpecOption{
		sandbox.WithSpecLabels(map[string]string{ownershipLabel: token}),
		sandbox.WithSpecKit(baseImage),
		sandbox.WithSpecKit(dockerTCPKit),
		sandbox.WithSpecStorageMount(sandbox.StorageMount{Role: sandbox.StorageRoleWorkspace, HostPath: cfg.workspace}),
	}
	for _, kit := range opts.kits {
		specOptions = append(specOptions, sandbox.WithSpecKit(kit))
	}
	// Resolve default secrets before the create request, so a failed preview
	// or secret lookup cannot trigger ownership reconciliation.
	spec, err := client.Sandboxes.BindDefaultSecrets(ctx, sandbox.NewSpec(specOptions...))
	if err != nil {
		return fmt.Errorf("create local sandbox %q: %w", name, err)
	}
	op, err := client.Sandboxes.BeginCreate(ctx, sandbox.WithCreateDisplayName(name), spec)
	if err != nil {
		// A transport failure or undecodable response may hide an accepted
		// request. Reconcile by label during cleanup, never by name alone.
		apiErr, ok := errors.AsType[*sandbox.Error](err)
		rejected := ok && apiErr.StatusCode >= http.StatusBadRequest && apiErr.StatusCode < http.StatusInternalServerError && apiErr.StatusCode != http.StatusRequestTimeout
		if !rejected && !errors.Is(err, sandbox.ErrNotSupported) {
			p.trackSandbox(name, &ownedSandbox{client: client, token: token})
		}
		return fmt.Errorf("create local sandbox %q: %w", name, err)
	}
	// Wait can fail even after the daemon has created the sandbox.
	p.trackSandbox(name, &ownedSandbox{client: client, id: op.ResourceID(), token: token})
	box, err := op.Wait(ctx)
	if err != nil {
		return fmt.Errorf("wait for local sandbox %q: %w", name, err)
	}
	if features.Actions["port.list"].Served {
		p.portsSDK = sdkPorts(box)
	}

	// CreatePort only accepts the sandbox port. Docker's unauthenticated
	// endpoint must be bound explicitly to the selected IPv4 loopback port.
	mapping := fmt.Sprintf("127.0.0.1:%d:2375/tcp", hostPort)
	if _, err := p.run(ctx, "ports", name, "--publish", mapping, "--format", "json"); err != nil {
		return fmt.Errorf("publish sbx Docker API: %w", err)
	}
	return nil
}

// sdkPortReader reports whether the SDK provided a complete TCP snapshot.
// A missing host field is unknown, not evidence that a lease was released.
type sdkPortReader func(context.Context) (ports []portPublication, complete bool, err error)

func sdkPorts(box *sandbox.Sandbox) sdkPortReader {
	return func(ctx context.Context) ([]portPublication, bool, error) {
		var ports []portPublication
		for port, err := range box.Ports(ctx, sandbox.ListPortsOptions{}) {
			if errors.Is(err, sandbox.ErrNotSupported) {
				return nil, false, nil
			}
			if err != nil {
				return nil, false, err
			}
			if len(port.Bindings) == 0 || port.Number < 1 || port.Number > 65535 {
				return nil, false, nil
			}
			for _, binding := range port.Bindings {
				if binding.HostIP == nil || binding.HostPort == nil || *binding.HostPort < 1 || *binding.HostPort > 65535 {
					return nil, false, nil
				}
				switch binding.Protocol {
				case sandbox.PortProtocolTCP, sandbox.PortProtocolTCP4, sandbox.PortProtocolTCP6:
				default:
					return nil, false, nil
				}
				ports = append(ports, portPublication{HostIP: *binding.HostIP, HostPort: *binding.HostPort, SandboxPort: port.Number, Protocol: string(binding.Protocol)})
			}
		}
		return ports, true, nil
	}
}

const ownershipLabel = "org.testcontainers.sbx.owner"

type ownedSandbox struct {
	client *sandbox.Client
	id     string
	token  string
}

// Persist a recovered ID across failed deletes. A missing result may mean
// creation is still in flight, so leave cleanup retryable.
func (s *ownedSandbox) delete(ctx context.Context, name string) error {
	if s.id == "" {
		box, err := s.client.Sandboxes.GetByDisplayName(ctx, name)
		if err != nil {
			return fmt.Errorf("resolve uncertain sandbox creation: %w", err)
		}
		if s.token == "" || box.ID() == "" || box.DisplayName() != name || box.Info().Labels[ownershipLabel] != s.token {
			return errors.New("cannot verify sandbox ownership")
		}
		s.id = box.ID()
	}
	// Publishing ports changes the revision. Delete by immutable ID without
	// using the handle's stale If-Match header.
	return s.client.Sandboxes.Delete(ctx, s.id)
}

func (p *Provider) trackSandbox(name string, owned *ownedSandbox) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.name = name
	p.ownedSDK = owned
}

// adoptCLI runs only after successful creation and detached promotion. The
// CLI may have started a daemon that was unavailable before creation. Keep
// CLI ownership unless both interfaces agree on the generated name and ID.
func (p *Provider) adoptCLI(ctx context.Context, cfg configuration, name string) {
	ctx, cancel := boundedContext(ctx, portCommandTimeout)
	defer cancel()
	client, err := p.localClient(ctx, cfg.appName)
	if err != nil {
		return
	}
	features, err := client.Features.Get(ctx)
	if err != nil || !features.Actions["sandbox.get"].Served || !features.Actions["sandbox.delete"].Served {
		return
	}
	data, err := p.run(ctx, "inspect", name, "--format", "json")
	if err != nil {
		return
	}
	var info struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if json.Unmarshal(data, &info) != nil || info.Name != name || info.ID == "" {
		return
	}
	box, err := client.Sandboxes.Get(ctx, info.ID)
	if err != nil || box.ID() != info.ID || box.DisplayName() != name {
		return
	}
	p.trackSandbox(name, &ownedSandbox{client: client, id: box.ID()})
	if features.Actions["port.list"].Served {
		p.portsSDK = sdkPorts(box)
	}
}

// sdkKits preserves CLI source precedence. A relative name like org/tools
// may refer to a local directory, even when it parses as an image name.
func (o options) sdkKits() bool {
	if len(o.kitArgs) > 0 {
		return false
	}
	for _, ref := range o.kits {
		image, explicit := strings.CutPrefix(ref, "oci://")
		if !explicit {
			if filepath.IsAbs(ref) || !strings.Contains(ref, "/") || strings.HasSuffix(ref, ".zip") || strings.Contains(ref, "://") {
				return false
			}
			if _, err := os.Stat(ref); !errors.Is(err, os.ErrNotExist) {
				return false
			}
		}
		if _, err := reference.ParseNormalizedNamed(image); err != nil {
			return false
		}
	}
	return true
}
