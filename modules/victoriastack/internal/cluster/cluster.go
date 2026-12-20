// Package cluster runs the containers of a VictoriaMetrics, VictoriaLogs or
// VictoriaTraces cluster: one or more storage nodes, one or more insert
// nodes and one or more select nodes, all attached to a dedicated Docker
// network.
//
// It holds the plumbing shared by the cluster packages of the module: [Run]
// starts the containers and tracks every created one, even when its startup
// fails, so that [Cluster.Terminate] can always remove them. The cluster
// packages build the container customizers (ports, flags, wait strategies)
// and expose their own, product-specific API on top of [Cluster].
//
// It also holds what the packages that run a single node of a cluster share:
// the "-storageNode" option of the insert and select nodes and the checks of
// that flag.
package cluster

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	dockernetwork "github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/network"
)

const (
	// Each cluster owns a dedicated Docker network with a unique ID.
	clusterLabel = "org.testcontainers.victoriastack.cluster"

	// failedStartCleanupTimeout bounds cleanup when the caller's context has expired.
	failedStartCleanupTimeout = time.Minute

	// removeNetworkAttempts is how many times the removal of the network is
	// attempted.
	removeNetworkAttempts = 5

	// removeNetworkInterval is the delay between two attempts to remove the
	// network.
	removeNetworkInterval = 500 * time.Millisecond
)

// Component describes a container of the cluster.
type Component struct {
	// Alias is the network alias of the container on the cluster network,
	// e.g. "vmstorage-0" or "vlinsert-1". It must be unique in the cluster,
	// and names the container in the returned errors.
	Alias string

	// SharedAlias, if not empty, is another network alias of the container,
	// shared by all the nodes of the same role, e.g. "vminsert" for
	// "vminsert-0" and "vminsert-1": Docker resolves it to all of them. It
	// must not be the Alias of a component.
	SharedAlias string

	// Image is the image of the container.
	Image string

	// Customizers are applied to the container request, after the one that
	// attaches the container to the cluster network with Alias.
	Customizers []testcontainers.ContainerCustomizer
}

// Spec describes the containers of a cluster.
type Spec struct {
	// Storages are the storage nodes.
	Storages []Component

	// Inserts are the insert nodes.
	Inserts []Component

	// Selects are the select nodes.
	Selects []Component
}

// validate checks that every component has an image.
func (s *Spec) validate() error {
	for _, comps := range [][]Component{s.Storages, s.Inserts, s.Selects} {
		for _, comp := range comps {
			if comp.Image == "" {
				return fmt.Errorf("image of %s must not be empty", comp.Alias)
			}
		}
	}

	return nil
}

// Frontends returns the components of n insert or select nodes running img,
// with the network aliases "<role>-0", "<role>-1", ... and the shared alias
// role, e.g. "vminsert". The customizers of each node are built by calling
// customizers, so that the nodes do not share the module wait strategies.
func Frontends(role, img string, n int, customizers func() []testcontainers.ContainerCustomizer) []Component {
	comps := make([]Component, n)
	for i := range comps {
		comps[i] = Component{
			Alias:       role + "-" + strconv.Itoa(i),
			SharedAlias: role,
			Image:       img,
			Customizers: customizers(),
		}
	}

	return comps
}

// Containers returns the containers of nodes.
func Containers(nodes []Node) []testcontainers.Container {
	ctrs := make([]testcontainers.Container, len(nodes))
	for i, node := range nodes {
		ctrs[i] = node.Container
	}

	return ctrs
}

// Node is a container of the cluster together with its network alias, so
// that errors name the right node even after failed nodes are dropped.
type Node struct {
	// Alias is the network alias of the container on the cluster network.
	Alias string

	// Container is the container of the node.
	Container testcontainers.Container

	cancelLogs context.CancelFunc
}

// Cluster represents the running containers of a cluster and its network.
type Cluster struct {
	network  *testcontainers.DockerNetwork
	storages []Node
	inserts  []Node
	selects  []Node

	// On startup failure, Docker may have created a node before the provider
	// could return its handle. Keep its ownership label until rollback finishes.
	rollbackNetworkID string
}

// Run creates a new Docker network and starts the containers described by
// spec on it: first the storage nodes, and then the insert nodes and the
// select nodes, the two roles concurrently. The nodes of each role are
// started one at a time, in order. Customizers shared across the insert and
// select roles must support concurrent use. Every container is
// attached to the network with its [Component.Alias] and
// [Component.SharedAlias], before its own customizers are applied.
//
// A component without an image is rejected before any resource is created.
// If startup fails, Run attempts to remove every resource it created, even
// when ctx is canceled. If resources remain, Run returns them in a partial
// cluster so the caller can retry Terminate.
func Run(ctx context.Context, spec Spec) (*Cluster, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}

	nw, err := network.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("new network: %w", err)
	}

	c := &Cluster{network: nw}
	if err := c.start(ctx, &spec); err != nil {
		c.rollbackNetworkID = nw.ID
		// Use a context that is not canceled, so the cleanup also happens when
		// the startup failed because ctx was canceled or timed out.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failedStartCleanupTimeout)
		defer cancel()
		if cleanupErr := c.Terminate(cleanupCtx); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
			if c.network != nil || c.rollbackNetworkID != "" || len(c.storages)+len(c.inserts)+len(c.selects) > 0 {
				return c, err
			}
		}
		return nil, err
	}

	return c, nil
}

// start runs all the containers of spec on c.network, recording every
// created container in c, even if its startup failed.
func (c *Cluster) start(ctx context.Context, spec *Spec) error {
	var err error
	if c.storages, err = c.runAll(ctx, spec.Storages); err != nil {
		return err
	}

	frontendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	startRole := func(comps []Component, nodes *[]Node) error {
		var err error
		*nodes, err = c.runAll(frontendCtx, comps)
		if err != nil {
			if frontendCtx.Err() != nil && ctx.Err() == nil && onlyCauses(err, func(cause error) bool { return errors.Is(cause, context.Canceled) }) {
				// The other role already reported the failure that canceled this one.
				return nil
			}
			cancel()
		}
		return err
	}

	var insertErr, selectErr error
	var wg sync.WaitGroup
	wg.Go(func() { insertErr = startRole(spec.Inserts, &c.inserts) })
	wg.Go(func() { selectErr = startRole(spec.Selects, &c.selects) })
	wg.Wait()
	return errors.Join(insertErr, selectErr)
}

// runAll starts the containers of comps one at a time, in order. It stops at
// the first failure, and returns the nodes created so far, including the one
// that failed to start, if it was created.
func (c *Cluster) runAll(ctx context.Context, comps []Component) ([]Node, error) {
	nodes := make([]Node, 0, len(comps))
	for _, comp := range comps {
		if err := ctx.Err(); err != nil {
			return nodes, fmt.Errorf("run %s: %w", comp.Alias, err)
		}
		node, err := c.run(ctx, comp)
		if node.Container != nil {
			nodes = append(nodes, node)
		}
		if err != nil {
			return nodes, err
		}
	}

	return nodes, nil
}

// run keeps the node's container handle even if startup fails after creation.
func (c *Cluster) run(ctx context.Context, comp Component) (Node, error) {
	node := Node{Alias: comp.Alias}
	aliases := []string{comp.Alias}
	if comp.SharedAlias != "" {
		aliases = append(aliases, comp.SharedAlias)
	}

	customizers := make([]testcontainers.ContainerCustomizer, 0, 2+len(comp.Customizers))
	customizers = append(customizers, network.WithNetwork(slices.Clone(aliases), c.network))
	customizers = append(customizers, comp.Customizers...)
	customizers = append(customizers, testcontainers.CustomizeRequestOption(func(req *testcontainers.GenericContainerRequest) error {
		if req.Reuse {
			return errors.New("cluster nodes cannot reuse an existing container")
		}
		if cfg := req.LogConsumerCfg; cfg != nil && len(cfg.Consumers) > 0 {
			req.LifecycleHooks = append(slices.Clip(req.LifecycleHooks), testcontainers.ContainerLifecycleHooks{
				PreCreates: []testcontainers.ContainerRequestHook{node.detachLogProducer},
			})
		}
		if modify := req.EndpointSettingsModifier; modify != nil {
			name := c.network.Name
			req.EndpointSettingsModifier = func(endpoints map[string]*dockernetwork.EndpointSettings) {
				endpoint := endpoints[name]
				modify(endpoints)
				if endpoint == nil {
					return // Secondary networks are attached after container creation.
				}
				if endpoints[name] == nil {
					endpoints[name] = endpoint
				}
				final := *endpoints[name]
				final.Aliases = slices.Clone(final.Aliases)
				for _, alias := range aliases {
					if !slices.Contains(final.Aliases, alias) {
						final.Aliases = append(final.Aliases, alias)
					}
				}
				endpoints[name] = &final
			}
		}
		req.Labels = ownedLabels(req.Labels, c.network.ID)
		if modify := req.ConfigModifier; modify != nil {
			req.ConfigModifier = func(cfg *container.Config) {
				modify(cfg)
				cfg.Labels = ownedLabels(cfg.Labels, c.network.ID)
				testcontainers.AddGenericLabels(cfg.Labels)
			}
		}
		return nil
	}))

	ctr, err := testcontainers.Run(ctx, comp.Image, customizers...)
	if ctr != nil {
		node.Container = ctr
	} else if node.cancelLogs != nil {
		node.cancelLogs()
	}
	if err != nil {
		return node, fmt.Errorf("run %s: %w", comp.Alias, err)
	}

	return node, nil
}

// detachLogProducer gives the built-in producer a container lifetime. At
// PreCreates the Docker provider has combined user and default hooks. Its
// final two PostStarts start the log producer and run readiness, respectively.
// PostStops gets the first chance to drain shutdown logs. The node also owns
// the producer's parent context in case removal bypasses PostStops.
func (node *Node) detachLogProducer(ctx context.Context, req testcontainers.ContainerRequest) error {
	if n := len(req.LifecycleHooks); n != 1 {
		return fmt.Errorf("detach log producer: expected one combined lifecycle hook group, got %d", n)
	}
	hooks := req.LifecycleHooks[0].PostStarts
	if len(hooks) < 2 {
		return fmt.Errorf("detach log producer: expected at least two post-start hooks, got %d", len(hooks))
	}
	i := len(hooks) - 2
	startProducer := hooks[i]
	logCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	node.cancelLogs = cancel
	hooks[i] = func(_ context.Context, ctr testcontainers.Container) error {
		return startProducer(logCtx, ctr)
	}
	return nil
}

// ownedLabels adds the cluster's ownership label to a private copy. A
// customizer may supply the same labels map to several containers.
func ownedLabels(labels map[string]string, networkID string) map[string]string {
	owned := make(map[string]string, len(labels)+1)
	maps.Copy(owned, labels)
	owned[clusterLabel] = networkID
	return owned
}

// Network returns the Docker network the cluster containers are attached
// to, or nil once it has been removed by [Cluster.Terminate].
func (c *Cluster) Network() *testcontainers.DockerNetwork {
	return c.network
}

// Storages returns the storage nodes, in the order of [Spec.Storages]. There
// are none once they have been removed by [Cluster.Terminate].
func (c *Cluster) Storages() []Node {
	return c.storages
}

// Inserts returns the insert nodes, in the order of [Spec.Inserts]. There
// are none once they have been removed by [Cluster.Terminate].
func (c *Cluster) Inserts() []Node {
	return c.inserts
}

// Selects returns the select nodes, in the order of [Spec.Selects]. There
// are none once they have been removed by [Cluster.Terminate].
func (c *Cluster) Selects() []Node {
	return c.selects
}

// Insert returns the container of the first insert node, or nil once it has
// been removed by [Cluster.Terminate]. The container is returned whatever its
// state, e.g. also when it has been stopped.
func (c *Cluster) Insert() testcontainers.Container {
	if len(c.inserts) == 0 {
		return nil
	}

	return c.inserts[0].Container
}

// Select returns the container of the first select node, or nil once it has
// been removed by [Cluster.Terminate]. The container is returned whatever its
// state, e.g. also when it has been stopped.
func (c *Cluster) Select() testcontainers.Container {
	if len(c.selects) == 0 {
		return nil
	}

	return c.selects[0].Container
}

// Terminate stops and removes the select, insert and storage containers, in
// this order, then removes any named volumes requested with
// [testcontainers.RemoveVolumes] once all nodes are gone. It attempts to
// remove the cluster network even if an earlier step failed and joins the errors.
//
// Terminate keeps failed node and network removals for the next call. Named
// volumes are removed only when requested on the current call. If a volume
// removal fails, pass the remaining volume names when retrying.
func (c *Cluster) Terminate(ctx context.Context, opts ...testcontainers.TerminateOption) error {
	var errs []error
	// Each node uses the caller's stop options. Volume removal belongs to
	// the cluster, after the last node releases its mounts.
	nodeOpts := append(slices.Clip(opts), testcontainers.RemoveVolumes())
	// terminateAll terminates the nodes and returns those that could not be
	// terminated.
	terminateAll := func(nodes []Node) []Node {
		var remaining []Node
		for _, node := range nodes {
			removed, err := node.terminate(ctx, nodeOpts...)
			if err != nil {
				errs = append(errs, fmt.Errorf("terminate %s: %w", node.Alias, err))
			}
			if !removed {
				remaining = append(remaining, node)
			}
		}

		return remaining
	}

	c.selects = terminateAll(c.selects)
	c.inserts = terminateAll(c.inserts)
	c.storages = terminateAll(c.storages)

	if c.rollbackNetworkID != "" {
		if err := c.removeUntrackedNodes(ctx); err != nil {
			errs = append(errs, err)
		} else {
			c.rollbackNetworkID = ""
		}
	}
	if len(c.selects)+len(c.inserts)+len(c.storages) == 0 && c.rollbackNetworkID == "" && len(opts) > 0 {
		if err := testcontainers.NewTerminateOptions(ctx, opts...).Cleanup(); err != nil {
			errs = append(errs, err)
		}
	}

	if c.network != nil {
		if err := removeNetwork(ctx, c.network); err != nil {
			errs = append(errs, err)
		} else {
			c.network = nil
		}
	}

	return errors.Join(errs...)
}

// terminate reports whether the node is gone, even if a lifecycle hook failed.
func (node *Node) terminate(ctx context.Context, opts ...testcontainers.TerminateOption) (bool, error) {
	err := node.Container.Terminate(ctx, opts...)
	if err != nil {
		if _, stateErr := node.Container.State(ctx); !errdefs.IsNotFound(stateErr) {
			return false, err
		}
		if onlyCauses(err, errdefs.IsNotFound) {
			err = nil
		}
	}
	if node.cancelLogs != nil {
		node.cancelLogs()
	}
	return true, err
}

// removeUntrackedNodes handles the case where Docker created a container
// but connecting a secondary network failed before its handle was returned.
// Tracked nodes must be retried through their lifecycle hooks.
func (c *Cluster) removeUntrackedNodes(ctx context.Context) error {
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	if err != nil {
		return fmt.Errorf("find untracked cluster nodes: %w", err)
	}
	defer cli.Close()
	nodes, err := cli.ContainerList(ctx, client.ContainerListOptions{
		All: true, Filters: make(client.Filters).Add("label", clusterLabel+"="+c.rollbackNetworkID),
	})
	if err != nil {
		return fmt.Errorf("find untracked cluster nodes: %w", err)
	}
	tracked := make(map[string]bool)
	for _, role := range [][]Node{c.selects, c.inserts, c.storages} {
		for _, node := range role {
			tracked[node.Container.GetContainerID()] = true
		}
	}
	var errs []error
	for _, node := range nodes.Items {
		if tracked[node.ID] {
			continue
		}
		_, err := cli.ContainerRemove(ctx, node.ID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		if err != nil && !errdefs.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("remove untracked cluster node %s: %w", node.ID, err))
		}
	}
	return errors.Join(errs...)
}

// onlyCauses checks every branch of a wrapped or joined error.
func onlyCauses(err error, matches func(error) bool) bool {
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		for _, cause := range joined.Unwrap() {
			if !onlyCauses(cause, matches) {
				return false
			}
		}
		return true
	}
	return matches(err)
}

// removeNetwork removes nw. Docker may not have released the endpoints of the
// containers that were just removed yet, so the removal is retried while it
// reports active endpoints.
func removeNetwork(ctx context.Context, nw *testcontainers.DockerNetwork) error {
	var err error
	for i := range removeNetworkAttempts {
		err = nw.Remove(ctx)
		if errdefs.IsNotFound(err) {
			return nil
		}
		if err == nil || !strings.Contains(err.Error(), "has active endpoints") || i == removeNetworkAttempts-1 {
			break
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("remove network: %w", errors.Join(err, ctx.Err()))
		case <-time.After(removeNetworkInterval):
		}
	}

	if err != nil {
		return fmt.Errorf("remove network: %w", err)
	}

	return nil
}

// ForceFlush calls [vmnode.ForceFlush] on each node's HTTP port.
// It tries every node and joins the errors, naming each node that failed.
func ForceFlush(ctx context.Context, port string, nodes []Node) error {
	var errs []error
	for _, node := range nodes {
		if err := vmnode.ForceFlush(ctx, node.Container, port); err != nil {
			errs = append(errs, fmt.Errorf("force flush %s: %w", node.Alias, err))
		}
	}

	return errors.Join(errs...)
}
