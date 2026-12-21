package sbx

import (
	"context"
	"fmt"
	"slices"

	sandbox "github.com/docker/sandbox-sdk/go"
)

func (p *Provider) create(ctx context.Context, cfg configuration, opts options, name string, hostPort int) error {
	// The CLI resolves namespaces, custom kit sources and shared kit arguments.
	if cfg.binary != "sbx" || cfg.appName != "" || len(opts.kits) > 0 || len(opts.kitArgs) > 0 {
		return p.createCLI(ctx, cfg, opts, name, hostPort)
	}
	client, err := sandbox.NewLocalClient()
	if err != nil {
		return p.createCLI(ctx, cfg, opts, name, hostPort)
	}
	return p.createLocal(ctx, client, cfg, name, hostPort)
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
