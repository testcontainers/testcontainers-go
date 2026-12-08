package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	dockernetwork "github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/cluster"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmnode"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// img is a small image that starts fast and serves "/health" on httpPort.
	// The cluster plumbing does not depend on what the containers run, so
	// every node runs a standalone VictoriaLogs.
	img      = "victoriametrics/victoria-logs:v1.55.0"
	httpPort = "9428/tcp"

	insertAlias = "insert"
	selectAlias = "select"

	// barrierTimeout bounds how long a frontend waits for the other one to
	// be created concurrently.
	barrierTimeout = 30 * time.Second
)

// recorder records the lifecycle events of the containers created with its
// customizers, the containers themselves and the networks they are attached
// to.
type recorder struct {
	mu         sync.Mutex
	events     []string
	containers []testcontainers.Container
	networks   map[string]struct{}
}

// customizer returns a customizer recording the events of the container with
// the given alias: "create <alias>" before it is created, and
// "ready <alias>" once its wait strategy succeeded.
func (r *recorder) customizer(alias string) testcontainers.CustomizeRequestOption {
	return testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PreCreates: []testcontainers.ContainerRequestHook{
			func(_ context.Context, req testcontainers.ContainerRequest) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.events = append(r.events, "create "+alias)
				if r.networks == nil {
					r.networks = map[string]struct{}{}
				}
				for _, name := range req.Networks {
					r.networks[name] = struct{}{}
				}
				return nil
			},
		},
		PostCreates: []testcontainers.ContainerHook{
			func(_ context.Context, ctr testcontainers.Container) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.containers = append(r.containers, ctr)
				return nil
			},
		},
		PostReadies: []testcontainers.ContainerHook{
			func(_ context.Context, _ testcontainers.Container) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.events = append(r.events, "ready "+alias)
				return nil
			},
		},
	})
}

// requireRemoved checks that every recorded container and network has been
// removed.
func (r *recorder) requireRemoved(t *testing.T) {
	t.Helper()

	ctx := context.Background()
	for _, ctr := range r.containers {
		_, err := ctr.State(ctx)
		require.ErrorContains(t, err, "No such container")
	}

	require.Len(t, r.networks, 1)
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, cli.Close())
	})

	for name := range r.networks {
		_, err := cli.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
		require.True(t, errdefs.IsNotFound(err), "inspect network %s: %v", name, err)
	}
}

// nodeCustomizers returns the customizers of a node: the given shared ones,
// then the recorder ones.
func nodeCustomizers(rec *recorder, alias string, shared ...testcontainers.ContainerCustomizer) []testcontainers.ContainerCustomizer {
	return append(slices.Clone(shared), rec.customizer(alias))
}

// baseCustomizers returns the customizers every node needs: the exposed
// port and a wait strategy.
func baseCustomizers() []testcontainers.ContainerCustomizer {
	return []testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
	}
}

// spec returns a cluster spec with the given number of storage nodes, aliased
// "storage-0", "storage-1", ..., and the insert and select nodes, all
// recorded by rec. The storage nodes share their base customizers, like the
// nodes of a role share the user customizers in the cluster packages.
func spec(rec *recorder, storageNodes int) cluster.Spec {
	shared := baseCustomizers()
	storages := make([]cluster.Component, storageNodes)
	for i := range storages {
		alias := "storage-" + strconv.Itoa(i)
		storages[i] = cluster.Component{Alias: alias, Image: img, Customizers: nodeCustomizers(rec, alias, shared...)}
	}

	return cluster.Spec{
		Storages: storages,
		Inserts:  []cluster.Component{{Alias: insertAlias, Image: img, Customizers: nodeCustomizers(rec, insertAlias, baseCustomizers()...)}},
		Selects:  []cluster.Component{{Alias: selectAlias, Image: img, Customizers: nodeCustomizers(rec, selectAlias, baseCustomizers()...)}},
	}
}

// cleanupCluster registers termination for every cluster returned by Run.
func cleanupCluster(t *testing.T, c *cluster.Cluster) {
	t.Helper()

	if c == nil {
		return
	}

	t.Cleanup(func() {
		require.NoError(t, c.Terminate(context.Background()))
	})
}

// runCluster starts a cluster and registers its termination as a test cleanup.
func runCluster(t *testing.T, s cluster.Spec) *cluster.Cluster {
	t.Helper()

	c, err := cluster.Run(context.Background(), s)
	cleanupCluster(t, c)
	require.NoError(t, err)
	require.NotNil(t, c)

	return c
}

// barrier is a customizer that blocks the creation of a container until n
// containers using it are being created, so it fails unless they are
// created concurrently.
type barrier struct {
	mu      sync.Mutex
	arrived int
	n       int
	all     chan struct{}
}

func newBarrier(n int) *barrier {
	return &barrier{n: n, all: make(chan struct{})}
}

func (b *barrier) customizer() testcontainers.CustomizeRequestOption {
	return testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PreCreates: []testcontainers.ContainerRequestHook{
			func(ctx context.Context, _ testcontainers.ContainerRequest) error {
				return b.wait(ctx)
			},
		},
	})
}

func (b *barrier) wait(ctx context.Context) error {
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.n {
		close(b.all)
	}
	b.mu.Unlock()

	select {
	case <-b.all:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(barrierTimeout):
		return errors.New("the containers were not created concurrently")
	}
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	var rec recorder

	s := spec(&rec, 2)
	frontends := newBarrier(2)
	s.Inserts[0].Customizers = append(s.Inserts[0].Customizers, frontends.customizer())
	s.Selects[0].Customizers = append(s.Selects[0].Customizers, frontends.customizer())

	// The customizers of a component are applied after the one attaching the
	// container to the cluster network.
	for _, comp := range []*cluster.Component{&s.Storages[0], &s.Storages[1], &s.Inserts[0], &s.Selects[0]} {
		comp.Customizers = append(comp.Customizers, testcontainers.CustomizeRequestOption(
			func(req *testcontainers.GenericContainerRequest) error {
				if len(req.Networks) != 1 {
					return fmt.Errorf("want 1 network, got %v", req.Networks)
				}
				return nil
			},
		))
	}

	c := runCluster(t, s)

	t.Run("start-order", func(t *testing.T) {
		rec.mu.Lock()
		events := slices.Clone(rec.events)
		rec.mu.Unlock()

		// The storage nodes are started one at a time, in order, and before
		// the frontends, which are started concurrently (see the barrier).
		require.Len(t, events, 8)
		require.Equal(t, []string{
			"create storage-0", "ready storage-0",
			"create storage-1", "ready storage-1",
		}, events[:4])
		require.ElementsMatch(t, []string{
			"create insert", "ready insert",
			"create select", "ready select",
		}, events[4:])
	})

	t.Run("nodes", func(t *testing.T) {
		nw := c.Network()
		require.NotNil(t, nw)
		require.Len(t, rec.networks, 1)
		require.Contains(t, rec.networks, nw.Name)

		storages := c.Storages()
		require.Len(t, storages, 2)

		nodes := make([]cluster.Node, 0, len(storages)+2)
		nodes = append(nodes, storages...)
		nodes = append(nodes,
			cluster.Node{Alias: insertAlias, Container: c.Insert()},
			cluster.Node{Alias: selectAlias, Container: c.Select()},
		)
		for i, node := range nodes {
			if i < len(storages) {
				require.Equal(t, "storage-"+strconv.Itoa(i), node.Alias)
			}
			require.NotNil(t, node.Container)

			aliases, err := node.Container.NetworkAliases(ctx)
			require.NoError(t, err)
			require.Contains(t, aliases[nw.Name], node.Alias)

			state, err := node.Container.State(ctx)
			require.NoError(t, err)
			require.True(t, state.Running)
		}
	})
}

type shutdownLog struct {
	received bool
}

func (l *shutdownLog) Accept(msg testcontainers.Log) {
	if strings.Contains(string(msg.Content), "frontend stopped") {
		l.received = true
	}
}

type blockingLog struct {
	entered chan struct{}
	release chan struct{}
}

func (l blockingLog) Accept(testcontainers.Log) {
	select {
	case l.entered <- struct{}{}:
		<-l.release
	case <-l.release:
	}
}

func TestRun_frontendLogLifetime(t *testing.T) {
	frontend := func(logs testcontainers.LogConsumer) cluster.Component {
		return cluster.Component{
			Alias: insertAlias, Image: "alpine:3",
			Customizers: []testcontainers.ContainerCustomizer{
				testcontainers.WithCmd("sh", "-c", `trap 'echo frontend stopped; exit 0' TERM; echo ready; while :; do sleep 0.1; done`),
				testcontainers.WithWaitStrategy(wait.ForLog("ready")),
				testcontainers.WithLogConsumers(logs),
			},
		}
	}

	t.Run("cancel after startup and retry teardown", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var logs shutdownLog
		insert := frontend(&logs)
		insert.Customizers = append(insert.Customizers, failStopOnce(insertAlias))
		c, err := cluster.Run(ctx, cluster.Spec{Inserts: []cluster.Component{insert}})
		cleanupCluster(t, c)
		require.NoError(t, err)
		cancel()

		require.ErrorContains(t, c.Terminate(t.Context()), "stop insert failed")
		require.NoError(t, c.Terminate(t.Context()))
		require.True(t, logs.received, "expected the frontend's shutdown log")
	})

	t.Run("container removed before teardown", func(t *testing.T) {
		ctx := t.Context()
		logs := blockingLog{entered: make(chan struct{}), release: make(chan struct{})}
		defer close(logs.release)
		c := runCluster(t, cluster.Spec{Inserts: []cluster.Component{frontend(logs)}})
		done := c.Insert().GetLogProductionErrorChannel()

		// Hold the producer in Accept so a natural EOF cannot mask a missing cancellation.
		select {
		case <-logs.entered:
		case <-time.After(barrierTimeout):
			t.Fatal("frontend log consumer never received a log")
		}
		cli, err := testcontainers.NewDockerClientWithOpts(ctx)
		require.NoError(t, err)
		defer cli.Close()
		_, err = cli.ContainerRemove(ctx, c.Insert().GetContainerID(), client.ContainerRemoveOptions{Force: true})
		require.NoError(t, err)
		require.NoError(t, c.Terminate(ctx))
		select {
		case err := <-done:
			require.Error(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("frontend log producer remained active after teardown")
		}
	})

	t.Run("sibling failure during startup", func(t *testing.T) {
		var logs shutdownLog
		var insertErr error
		insert := frontend(&logs)
		insertReady := make(chan struct{})
		insert.Customizers = append(insert.Customizers, testcontainers.WithAdditionalWaitStrategy(wait.ForNop(func(ctx context.Context, _ wait.StrategyTarget) error {
			close(insertReady)
			waitCtx, cancel := context.WithTimeout(ctx, barrierTimeout)
			defer cancel()
			<-waitCtx.Done()
			insertErr = waitCtx.Err()
			return insertErr
		})))
		failSelect := errors.New("select failed")
		s := cluster.Spec{
			Inserts: []cluster.Component{insert},
			Selects: []cluster.Component{{Alias: selectAlias, Image: "alpine:3", Customizers: []testcontainers.ContainerCustomizer{
				testcontainers.CustomizeRequestOption(func(*testcontainers.GenericContainerRequest) error {
					select {
					case <-insertReady:
						return failSelect
					case <-time.After(barrierTimeout):
						return errors.New("insert did not become ready")
					}
				}),
			}}},
		}

		c, err := cluster.Run(t.Context(), s)
		cleanupCluster(t, c)
		require.ErrorIs(t, err, failSelect)
		require.ErrorIs(t, insertErr, context.Canceled)
		require.Nil(t, c)
		require.True(t, logs.received, "expected the frontend's shutdown log during rollback")
	})
}

func TestRun_emptyImage(t *testing.T) {
	var rec recorder

	s := spec(&rec, 2)
	s.Inserts[0].Image = ""

	c, err := cluster.Run(context.Background(), s)
	cleanupCluster(t, c)
	require.EqualError(t, err, "image of insert must not be empty")
	require.Nil(t, c)

	// The spec is rejected before any container is created.
	require.Empty(t, rec.events)
}

func TestRun_storageFailureCleansUp(t *testing.T) {
	var rec recorder

	s := spec(&rec, 3)
	// An unknown flag makes the second storage node exit at startup.
	s.Storages[1].Customizers = append(s.Storages[1].Customizers, testcontainers.WithCmdArgs("-unknownFlag=1"))

	c, err := cluster.Run(context.Background(), s)
	cleanupCluster(t, c)
	require.ErrorContains(t, err, "run storage-1: ")
	require.Nil(t, c)

	// The startup stops at the failing node: the next storage node and the
	// frontends are never created.
	require.Equal(t, []string{"create storage-0", "ready storage-0", "create storage-1"}, rec.events)
	require.Len(t, rec.containers, 2)
	rec.requireRemoved(t)
}

func TestRun_secondaryNetworkFailureCleansUp(t *testing.T) {
	ctx := context.Background()
	name := fmt.Sprintf("victoriastack-network-failure-%d", time.Now().UnixNano())
	s := spec(&recorder{}, 2)
	s.Storages[0].Customizers = append(s.Storages[0].Customizers, failStopOnce("storage-0"))
	// Docker creates the container on the cluster network, then refuses
	// to attach it to the incompatible host network.
	s.Storages[1].Customizers = append(s.Storages[1].Customizers,
		testcontainers.WithName(name),
		testcontainers.WithConfigModifier(func(cfg *container.Config) {
			cfg.Labels = map[string]string{"fixture": "storage"}
		}),
		network.WithNetworkName(nil, "host"))
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	require.NoError(t, err)
	defer cli.Close()
	defer func() {
		_, err := cli.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		if !errdefs.IsNotFound(err) {
			require.NoError(t, err)
		}
	}()

	c, err := cluster.Run(ctx, s)
	cleanupCluster(t, c)
	require.ErrorContains(t, err, "network connect")
	require.ErrorContains(t, err, "stop storage-0 failed")
	require.NotNil(t, c)
	require.Len(t, c.Storages(), 1)
	state, err := c.Storages()[0].Container.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)
	_, err = cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	require.ErrorIs(t, err, errdefs.ErrNotFound)
}

func TestRun_preservesCleanupLabels(t *testing.T) {
	labels := map[string]string{"fixture": "storage"}
	s := cluster.Spec{Storages: spec(&recorder{}, 1).Storages}
	s.Storages[0].Customizers = append(s.Storages[0].Customizers,
		testcontainers.WithConfigModifier(func(cfg *container.Config) { cfg.Labels = labels }))
	c := runCluster(t, s)

	info, err := c.Storages()[0].Container.Inspect(context.Background())
	require.NoError(t, err)
	require.Subset(t, info.Config.Labels, testcontainers.GenericLabels())
	require.Equal(t, c.Network().ID, info.Config.Labels["org.testcontainers.victoriastack.cluster"])
	require.Equal(t, "storage", info.Config.Labels["fixture"])
	require.Equal(t, map[string]string{"fixture": "storage"}, labels)
}

func TestRun_secondaryNetworkAliases(t *testing.T) {
	ctx := context.Background()
	second, err := network.New(ctx)
	testcontainers.CleanupNetwork(t, second)
	require.NoError(t, err)
	s := cluster.Spec{Storages: spec(&recorder{}, 1).Storages}
	s.Storages[0].Customizers = append(s.Storages[0].Customizers,
		network.WithNetwork([]string{"second-storage"}, second),
		testcontainers.WithEndpointSettingsModifier(func(endpoints map[string]*dockernetwork.EndpointSettings) {
			for name := range endpoints {
				endpoints[name] = &dockernetwork.EndpointSettings{Aliases: []string{"custom-storage"}}
			}
		}),
		testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PostCreates: []testcontainers.ContainerHook{func(ctx context.Context, ctr testcontainers.Container) error {
				aliases, err := ctr.NetworkAliases(ctx)
				if err != nil {
					return err
				}
				if !slices.Contains(aliases[second.Name], "second-storage") {
					return errors.New("secondary network alias missing at container creation")
				}
				return nil
			}},
		}))
	s.Storages[0].SharedAlias = "shared-storage"
	c := runCluster(t, s)
	aliases, err := c.Storages()[0].Container.NetworkAliases(ctx)
	require.NoError(t, err)
	require.Subset(t, aliases[c.Network().Name], []string{"storage-0", "shared-storage", "custom-storage"})
}

func TestRun_frontendFailureCancelsSibling(t *testing.T) {
	t.Run("canceled", func(t *testing.T) { testFrontendCancellation(t, nil) })
	t.Run("canceled-with-independent-failure", func(t *testing.T) {
		testFrontendCancellation(t, errors.New("independent insert failure"))
	})
}

func testFrontendCancellation(t *testing.T, hookErr error) {
	t.Helper()
	var rec recorder
	s := frontendSpec(&rec, 3, 1)
	insertCreated := make(chan struct{})
	var insertWaitErr error
	s.Inserts[0].Customizers = append(s.Inserts[0].Customizers,
		testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PostCreates: []testcontainers.ContainerHook{
				func(ctx context.Context, _ testcontainers.Container) error {
					close(insertCreated)
					waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					<-waitCtx.Done()
					insertWaitErr = waitCtx.Err()
					return errors.Join(insertWaitErr, hookErr)
				},
			},
		}),
	)
	failSelect := errors.New("failing select node")
	s.Selects[0].Customizers = append(s.Selects[0].Customizers,
		testcontainers.CustomizeRequestOption(func(*testcontainers.GenericContainerRequest) error {
			select {
			case <-insertCreated:
				return failSelect
			case <-time.After(barrierTimeout):
				return errors.New("timed out waiting for insert creation")
			}
		}),
	)

	c, err := cluster.Run(context.Background(), s)
	cleanupCluster(t, c)
	require.ErrorIs(t, insertWaitErr, context.Canceled)
	require.ErrorIs(t, err, failSelect)
	require.ErrorContains(t, err, "run select-0: ")
	if hookErr == nil {
		require.NotErrorIs(t, err, context.Canceled)
	} else {
		require.ErrorIs(t, err, hookErr)
	}
	require.Nil(t, c)
	require.NotContains(t, rec.events, "create insert-1")
	require.Len(t, rec.containers, 2)
	rec.requireRemoved(t)
}

func TestRun_parentCancelsFrontendStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var rec recorder
	s := frontendSpec(&rec, 2, 2)
	frontends := newBarrier(2)
	cancelParent := testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PreCreates: []testcontainers.ContainerRequestHook{
			func(frontendCtx context.Context, _ testcontainers.ContainerRequest) error {
				cancel()
				return frontendCtx.Err()
			},
		},
	})
	for _, comp := range []*cluster.Component{&s.Inserts[0], &s.Selects[0]} {
		comp.Customizers = append(comp.Customizers, frontends.customizer(), cancelParent)
	}

	c, err := cluster.Run(ctx, s)
	cleanupCluster(t, c)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "run insert-0: ")
	require.ErrorContains(t, err, "run select-0: ")
	require.Nil(t, c)
	require.ElementsMatch(t, []string{"create storage-0", "ready storage-0", "create insert-0", "create select-0"}, rec.events)
	require.Len(t, rec.containers, 1)
	rec.requireRemoved(t)
}

func TestRun_returnsBothFrontendErrors(t *testing.T) {
	s := spec(&recorder{}, 0)
	frontends := newBarrier(2)
	failTogether := func(err error) testcontainers.CustomizeRequestOption {
		return func(*testcontainers.GenericContainerRequest) error {
			if err := frontends.wait(t.Context()); err != nil {
				return err
			}
			return err
		}
	}
	failInsert, failSelect := errors.New("invalid insert"), errors.New("invalid select")
	s.Inserts[0].Customizers = append(s.Inserts[0].Customizers, failTogether(failInsert))
	s.Selects[0].Customizers = append(s.Selects[0].Customizers, failTogether(failSelect))
	c, err := cluster.Run(context.Background(), s)
	cleanupCluster(t, c)
	require.ErrorIs(t, err, failInsert)
	require.ErrorIs(t, err, failSelect)
	require.Nil(t, c)
}

func TestRun_rejectsReuseOfExistingContainer(t *testing.T) {
	ctx := context.Background()
	existing, err := testcontainers.Run(ctx, img, baseCustomizers()...)
	testcontainers.CleanupContainer(t, existing)
	require.NoError(t, err)
	inspect, err := existing.Inspect(ctx)
	require.NoError(t, err)

	s := spec(&recorder{}, 1)
	s.Storages[0].Customizers = append(s.Storages[0].Customizers,
		testcontainers.WithReuseByName(strings.TrimPrefix(inspect.Name, "/")))
	c, err := cluster.Run(ctx, s)
	cleanupCluster(t, c)
	require.ErrorContains(t, err, "cluster nodes cannot reuse an existing container")
	require.Nil(t, c)
	state, err := existing.State(ctx)
	require.NoError(t, err)
	require.True(t, state.Running)
}

func TestRun_canceledContextCleansUp(t *testing.T) {
	var rec recorder
	var cleanupHasDeadline bool
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s := spec(&rec, 2)
	// Cancel the context once the first storage node is ready: the next one
	// fails to start, and the cleanup must not use the canceled context.
	s.Storages[0].Customizers = append(s.Storages[0].Customizers,
		testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PreTerminates: []testcontainers.ContainerHook{
				func(ctx context.Context, _ testcontainers.Container) error {
					_, cleanupHasDeadline = ctx.Deadline()
					return nil
				},
			},
			PostReadies: []testcontainers.ContainerHook{
				func(context.Context, testcontainers.Container) error {
					cancel()
					return nil
				},
			},
		}),
	)

	c, err := cluster.Run(ctx, s)
	cleanupCluster(t, c)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "run storage-1: ")
	require.Nil(t, c)

	require.True(t, cleanupHasDeadline)
	require.NotEmpty(t, rec.containers)
	rec.requireRemoved(t)
}

func TestCluster_Terminate(t *testing.T) {
	ctx := context.Background()
	var rec recorder

	c := runCluster(t, spec(&rec, 2))
	require.Len(t, rec.containers, 4)

	require.NoError(t, c.Terminate(ctx))
	rec.requireRemoved(t)

	// The cluster no longer holds any resource, and terminating it again is
	// a no-op.
	require.Empty(t, c.Storages())
	require.Nil(t, c.Insert())
	require.Nil(t, c.Select())
	require.Nil(t, c.Network())

	require.NoError(t, c.Terminate(ctx))
}

func TestCluster_Terminate_acceptsPreviouslyRemovedResources(t *testing.T) {
	ctx := context.Background()
	c := runCluster(t, cluster.Spec{Storages: spec(&recorder{}, 1).Storages})
	require.NoError(t, c.Storages()[0].Container.Terminate(ctx))
	require.NoError(t, c.Network().Remove(ctx))

	require.NoError(t, c.Terminate(ctx))
	require.Empty(t, c.Storages())
	require.Nil(t, c.Network())
}

func TestCluster_Terminate_namedVolumes(t *testing.T) {
	ctx := context.Background()
	name := fmt.Sprintf("victoriastack-terminate-%d", time.Now().UnixNano())
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })
	t.Cleanup(func() {
		_, err := cli.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: true})
		require.NoError(t, err)
	})
	s := spec(&recorder{}, 1)
	s.Storages[0].Customizers = append(s.Storages[0].Customizers,
		testcontainers.WithMounts(testcontainers.VolumeMount(name, "/data")))
	c := runCluster(t, s)
	require.NoError(t, c.Terminate(ctx, testcontainers.RemoveVolumes(name)))
	_, err = cli.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	require.ErrorIs(t, err, errdefs.ErrNotFound)
}

func TestCluster_Terminate_retriesVolumeCleanup(t *testing.T) {
	ctx := context.Background()
	name := fmt.Sprintf("victoriastack-retry-%d", time.Now().UnixNano())
	inUse := name + "-in-use"
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })
	t.Cleanup(func() {
		_, err := cli.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: true})
		require.NoError(t, err)
	})
	_, err = cli.VolumeCreate(ctx, client.VolumeCreateOptions{Name: name})
	require.NoError(t, err)
	holder, err := testcontainers.Run(ctx, img,
		testcontainers.WithMounts(testcontainers.VolumeMount(inUse, "/data")))
	testcontainers.CleanupContainer(t, holder, testcontainers.RemoveVolumes(inUse))
	require.NoError(t, err)

	c := runCluster(t, cluster.Spec{Storages: spec(&recorder{}, 1).Storages})
	err = c.Terminate(ctx, testcontainers.RemoveVolumes(name, inUse))
	require.ErrorContains(t, err, inUse)
	require.Empty(t, c.Storages())
	require.Nil(t, c.Network())
	_, err = cli.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	require.ErrorIs(t, err, errdefs.ErrNotFound)

	// A new volume can reuse the name that was removed on the first attempt.
	_, err = cli.VolumeCreate(ctx, client.VolumeCreateOptions{Name: name})
	require.NoError(t, err)
	require.NoError(t, holder.Terminate(ctx))
	require.NoError(t, c.Terminate(ctx))
	_, err = cli.VolumeInspect(ctx, inUse, client.VolumeInspectOptions{})
	require.NoError(t, err)
	require.NoError(t, c.Terminate(ctx, testcontainers.RemoveVolumes(inUse)))
	_, err = cli.VolumeInspect(ctx, inUse, client.VolumeInspectOptions{})
	require.ErrorIs(t, err, errdefs.ErrNotFound)
	_, err = cli.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	require.NoError(t, err)
}

func TestCluster_Terminate_reportsPostRemovalHookFailureOnce(t *testing.T) {
	ctx := context.Background()
	s := cluster.Spec{Storages: spec(&recorder{}, 1).Storages}
	hookErr := errors.New("post-terminate failed")
	s.Storages[0].Customizers = append(s.Storages[0].Customizers,
		testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PostTerminates: []testcontainers.ContainerHook{
				func(context.Context, testcontainers.Container) error { return hookErr },
			},
		}),
	)
	c := runCluster(t, s)
	require.ErrorIs(t, c.Terminate(ctx), hookErr)
	require.Empty(t, c.Storages())
	require.Nil(t, c.Network())
	require.NoError(t, c.Terminate(ctx))
}

func TestCluster_Terminate_order(t *testing.T) {
	ctx := context.Background()
	var (
		mu         sync.Mutex
		terminated []string
	)

	s := spec(&recorder{}, 2)
	for _, comp := range []*cluster.Component{&s.Storages[0], &s.Storages[1], &s.Inserts[0], &s.Selects[0]} {
		alias := comp.Alias
		comp.Customizers = append(comp.Customizers,
			testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
				PreTerminates: []testcontainers.ContainerHook{
					func(context.Context, testcontainers.Container) error {
						mu.Lock()
						defer mu.Unlock()
						terminated = append(terminated, alias)
						return nil
					},
				},
			}),
		)
	}

	c := runCluster(t, s)
	require.NoError(t, c.Terminate(ctx))

	require.Equal(t, []string{"select", "insert", "storage-0", "storage-1"}, terminated)
}

func TestCluster_Terminate_networkInUse(t *testing.T) {
	ctx := context.Background()

	c := runCluster(t, spec(&recorder{}, 1))
	nw := c.Network()

	// A container that is not part of the cluster keeps the network in use.
	other, err := testcontainers.Run(ctx, img,
		testcontainers.WithExposedPorts(httpPort),
		testcontainers.WithWaitStrategy(vmnode.HealthWait(httpPort)),
		network.WithNetwork([]string{"other"}, nw),
	)
	testcontainers.CleanupContainer(t, other)
	require.NoError(t, err)

	// The cluster containers are removed, but the network removal fails
	// after the retries: the network is kept for the next Terminate call.
	err = c.Terminate(ctx)
	require.ErrorContains(t, err, "remove network: ")
	require.ErrorContains(t, err, "has active endpoints")
	require.Empty(t, c.Storages())
	require.Nil(t, c.Insert())
	require.Nil(t, c.Select())
	require.Same(t, nw, c.Network())

	require.NoError(t, other.Terminate(ctx))
	require.NoError(t, c.Terminate(ctx))
	require.Nil(t, c.Network())
}

// failStopOnce returns a customizer whose PreStops hook fails the first
// time it is called, so that the first Terminate of the container fails
// before stopping it, and the next one succeeds.
func failStopOnce(alias string) testcontainers.CustomizeRequestOption {
	var failed bool
	return testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PreStops: []testcontainers.ContainerHook{
			func(context.Context, testcontainers.Container) error {
				if failed {
					return nil
				}
				failed = true
				return errors.New("stop " + alias + " failed")
			},
		},
	})
}

func TestCluster_Terminate_containerFailure(t *testing.T) {
	ctx := context.Background()
	var rec recorder

	s := spec(&rec, 3)
	// The first and the last storage nodes and the insert node fail to
	// terminate once, while the others are removed: the kept storage nodes
	// stay in order.
	for _, comp := range []*cluster.Component{&s.Storages[0], &s.Storages[2], &s.Inserts[0]} {
		comp.Customizers = append(comp.Customizers, failStopOnce(comp.Alias))
	}

	c := runCluster(t, s)
	storages := c.Storages()
	require.Len(t, storages, 3)
	insert := c.Insert()

	err := c.Terminate(ctx)
	require.ErrorContains(t, err, "terminate storage-0: ")
	require.ErrorContains(t, err, "stop storage-0 failed")
	require.ErrorContains(t, err, "terminate storage-2: ")
	require.ErrorContains(t, err, "stop storage-2 failed")
	require.ErrorContains(t, err, "terminate insert: ")
	require.ErrorContains(t, err, "stop insert failed")
	require.NotContains(t, err.Error(), "terminate storage-1")
	require.NotContains(t, err.Error(), "terminate select")
	// The kept containers still use the network, so it cannot be removed.
	require.ErrorContains(t, err, "remove network: ")

	// Only the nodes that could not be removed are kept.
	require.Equal(t, []cluster.Node{storages[0], storages[2]}, c.Storages())
	require.Same(t, insert, c.Insert())
	require.Nil(t, c.Select())
	require.NotNil(t, c.Network())

	for _, ctr := range []testcontainers.Container{storages[0].Container, storages[2].Container, insert} {
		state, err := ctr.State(ctx)
		require.NoError(t, err)
		require.True(t, state.Running)
	}
	_, err = storages[1].Container.State(ctx)
	require.ErrorContains(t, err, "No such container")

	// The next call only retries the failed steps, and succeeds.
	require.NoError(t, c.Terminate(ctx))
	require.Empty(t, c.Storages())
	require.Nil(t, c.Insert())
	require.Nil(t, c.Select())
	require.Nil(t, c.Network())
	rec.requireRemoved(t)
}

func TestForceFlush(t *testing.T) {
	ctx := context.Background()

	c := runCluster(t, spec(&recorder{}, 2))

	require.NoError(t, cluster.ForceFlush(ctx, httpPort, c.Storages()))

	// Both nodes report an error for an unexposed port.
	err := cluster.ForceFlush(ctx, "1234/tcp", c.Storages())
	require.ErrorContains(t, err, "force flush storage-0:")
	require.ErrorContains(t, err, "force flush storage-1:")
}

// frontendSpec returns a cluster spec with one storage node, and the given
// numbers of insert and select nodes, aliased "insert-0", "insert-1", ... and
// "select-0", "select-1", ..., with the shared aliases "insert" and "select".
// The nodes of each role share their base customizers.
func frontendSpec(rec *recorder, inserts, selects int) cluster.Spec {
	s := spec(rec, 1)

	frontends := func(role string, n int) []cluster.Component {
		shared := baseCustomizers()
		comps := make([]cluster.Component, n)
		for i := range comps {
			alias := role + "-" + strconv.Itoa(i)
			comps[i] = cluster.Component{Alias: alias, SharedAlias: role, Image: img, Customizers: nodeCustomizers(rec, alias, shared...)}
		}

		return comps
	}

	s.Inserts = frontends(insertAlias, inserts)
	s.Selects = frontends(selectAlias, selects)

	return s
}

func TestRun_multipleFrontends(t *testing.T) {
	ctx := context.Background()
	var rec recorder

	s := frontendSpec(&rec, 2, 3)
	// The first insert and select nodes are created concurrently.
	frontends := newBarrier(2)
	s.Inserts[0].Customizers = append(s.Inserts[0].Customizers, frontends.customizer())
	s.Selects[0].Customizers = append(s.Selects[0].Customizers, frontends.customizer())

	c := runCluster(t, s)

	t.Run("start-order", func(t *testing.T) {
		rec.mu.Lock()
		events := slices.Clone(rec.events)
		rec.mu.Unlock()

		require.Equal(t, []string{"create storage-0", "ready storage-0"}, events[:2])

		// The nodes of each role are started one at a time, in order.
		byRole := func(role string) []string {
			var filtered []string
			for _, e := range events[2:] {
				if strings.HasSuffix(e, " "+role+"-0") || strings.HasSuffix(e, " "+role+"-1") || strings.HasSuffix(e, " "+role+"-2") {
					filtered = append(filtered, e)
				}
			}
			return filtered
		}
		require.Equal(t, []string{"create insert-0", "ready insert-0", "create insert-1", "ready insert-1"}, byRole(insertAlias))
		require.Equal(t, []string{
			"create select-0", "ready select-0",
			"create select-1", "ready select-1",
			"create select-2", "ready select-2",
		}, byRole(selectAlias))
	})

	t.Run("nodes", func(t *testing.T) {
		nw := c.Network()

		for role, nodes := range map[string][]cluster.Node{insertAlias: c.Inserts(), selectAlias: c.Selects()} {
			for i, node := range nodes {
				require.Equal(t, role+"-"+strconv.Itoa(i), node.Alias)

				aliases, err := node.Container.NetworkAliases(ctx)
				require.NoError(t, err)
				require.Contains(t, aliases[nw.Name], node.Alias)
				require.Contains(t, aliases[nw.Name], role)
			}
		}

		require.Len(t, c.Inserts(), 2)
		require.Len(t, c.Selects(), 3)
		require.Same(t, c.Inserts()[0].Container, c.Insert())
		require.Same(t, c.Selects()[0].Container, c.Select())
	})

	t.Run("terminate", func(t *testing.T) {
		require.NoError(t, c.Terminate(ctx))
		require.Empty(t, c.Inserts())
		require.Empty(t, c.Selects())
		rec.requireRemoved(t)
	})
}

func TestRun_multipleFrontendsFailureCleansUp(t *testing.T) {
	var rec recorder

	s := frontendSpec(&rec, 3, 1)
	// An unknown flag makes the second insert node exit at startup.
	s.Inserts[1].Customizers = append(s.Inserts[1].Customizers, testcontainers.WithCmdArgs("-unknownFlag=1"))

	c, err := cluster.Run(context.Background(), s)
	cleanupCluster(t, c)
	require.ErrorContains(t, err, "run insert-1: ")
	require.Nil(t, c)

	// The insert nodes after the failing one are never created.
	rec.mu.Lock()
	events := slices.Clone(rec.events)
	rec.mu.Unlock()
	require.NotContains(t, events, "create insert-2")

	rec.requireRemoved(t)
}
