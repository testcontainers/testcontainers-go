package sbx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	sandbox "github.com/docker/sandbox-sdk/go"
)

func (p *Provider) create(ctx context.Context, cfg configuration, opts options, name string, hostPort int) error {
	// The CLI resolves custom kit sources and shared kit arguments.
	if cfg.binary != "sbx" || len(opts.kits) > 0 || len(opts.kitArgs) > 0 {
		return p.createCLI(ctx, cfg, opts, name, hostPort)
	}
	client, err := p.localClient(ctx, cfg.appName)
	if err != nil {
		return p.createCLI(ctx, cfg, opts, name, hostPort)
	}
	return p.createLocal(ctx, client, cfg, name, hostPort)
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

func (p *Provider) createLocal(ctx context.Context, client *sandbox.Client, cfg configuration, name string, hostPort int) error {
	// The CLI can start a stopped daemon and work with older deployments.
	// Only fall back before issuing any mutating request.
	features, err := client.Features.Get(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	action := features.Actions["sandbox.create"]
	if err != nil || !action.Served || !slices.Contains(action.Inputs, "storage.host_path") {
		return p.createCLI(ctx, cfg, options{}, name, hostPort)
	}
	box, err := client.Sandboxes.Create(ctx,
		sandbox.WithCreateDisplayName(name),
		sandbox.WithSpecKit(baseImage),
		sandbox.WithSpecKit(dockerTCPKit),
		sandbox.WithSpecStorageMount(sandbox.StorageMount{Role: sandbox.StorageRoleWorkspace, HostPath: cfg.workspace}),
	)
	if err != nil {
		return fmt.Errorf("create local sandbox %q: %w", name, err)
	}
	// Publishing ports changes the revision. Delete by immutable ID without
	// using the handle's stale If-Match header.
	p.mu.Lock()
	p.name = name
	if features.Actions["port.list"].Served {
		p.portsSDK = sdkPorts(box)
	}
	p.deleteSDK = func(ctx context.Context) error { return client.Sandboxes.Delete(ctx, box.ID()) }
	p.mu.Unlock()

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
				protocol := string(binding.Protocol)
				// Lease records use tcp4 for explicit IPv4 loopback mappings.
				if protocol == "tcp" && *binding.HostIP == "127.0.0.1" {
					protocol = "tcp4"
				}
				ports = append(ports, portPublication{HostIP: *binding.HostIP, HostPort: *binding.HostPort, SandboxPort: port.Number, Protocol: protocol})
			}
		}
		return ports, true, nil
	}
}
