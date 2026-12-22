# Docker Sandboxes (sbx)

Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

The sbx module runs Testcontainers for Go inside a [Docker Sandbox](https://docs.docker.com/ai/sandboxes/). It registers an optional runtime provider. The first operation that needs a Docker client starts one sandbox for the test process, before client discovery and Ryuk. Containers and native Compose stacks in that process use the same sandbox.

## Prerequisites and selection

Install a supported Docker `sbx` CLI on a host that can run sandboxes with local IPv4 TCP and UDP port publishing. Authenticate the CLI with `sbx login` before running tests; the provider uses existing authentication and does not log in for you. See [Using Docker Sandboxes](../system_requirements/using_sbx.md) for host setup, CI login, and configured CLI namespaces.

The module is on `main` and cannot be fetched as a released module until it is published. After release, add the module dependency and import it in a test package:

```shell
go get github.com/testcontainers/testcontainers-go/modules/sbx
```

```go
import _ "github.com/testcontainers/testcontainers-go/modules/sbx"
```

The import registers `sbx`; adding the dependency alone does not. Registration does not start a sandbox.

`go test ./...` runs a separate test binary for each package. Every binary that uses Testcontainers with sbx must import the module, directly or through a shared test helper, or use a harness that registers it in that binary.

Select the provider before any Testcontainers operation:

```shell
TESTCONTAINERS_PROVIDER=sbx go test ./...
```

You can instead set `provider=sbx` in `~/.testcontainers.properties`. The environment variable takes precedence over the properties file. Select sbx for the test process before any Testcontainers operation.

The sbx module requires Go 1.27 or later. By default, it uses the Docker Sandboxes Go SDK to create a sandbox on a running local daemon that supports host workspace mounts. The provider requests `sbx/shell:1.0.0` and `sbx/docker-tcp:latest`, mounts the workspace, and saves the sandbox ID for cleanup.

!!! warning "Stored credentials and kits"
    On a compatible daemon, the SDK can automatically bind a stored default sbx secret when a kit declares a matching service and accepts the secret type, even if the credential declaration is optional. This can include a GitHub token or an OAuth refresh token, depending on the service. Review the kits and their dependencies before running tests, and use only kits you trust with that access.

    The provider has no per-run credential override. Use `sbx secret ls` to inspect stored secrets and `sbx secret set` to change a default. Changing a default can also affect other sandboxes that use the same secret store. To avoid a binding, omit the optional kit that requests it or run tests under a separate OS user or VM with a credential store that lacks the matching secret.

Keep the `sbx` CLI installed. When the daemon supports listing ports, the provider reads TCP bindings through the SDK to verify the Docker endpoint and track container ports. It uses the CLI for incomplete binding data or checks that include UDP. The provider also uses the CLI to publish the Docker API on IPv4 loopback, manage TCP and UDP port mappings, and mount and unmount host paths while containers run.

A custom executable keeps the entire lifecycle on the CLI. Local paths, `.zip` kits, Git sources, and `WithKitArgs` select CLI creation. An unprefixed reference with no `/` also uses the CLI, even if the path does not exist. For unprefixed references containing `/`, an existing local path takes precedence over an OCI image. Prefix a valid OCI image reference with `oci://` to skip local path checks and allow the SDK to use an image name with no `/`.

The provider also uses the CLI if it cannot discover a compatible local daemon before creation. This lets the CLI start a stopped daemon. After `sbx run --detach`, the provider compares the sandbox ID and name from `sbx inspect` with the SDK response. When both match on a compatible daemon, the SDK handles port discovery and cleanup. Otherwise the provider continues using the CLI. Once SDK creation starts, the provider returns any creation error without retrying through the CLI.

## Module Reference

### Configure function

The sbx module exposes a function to configure the registered provider before the first Testcontainers operation:

```golang
func Configure(opts ...Option) error
```

Call it in `TestMain` before `m.Run()` or provider health checks. It does not start a sandbox or select the provider; select sbx through `TESTCONTAINERS_PROVIDER` or the `provider` property. If another provider is selected, the sbx configuration is unused.

Before using this example, save the [local example kit](#local-example-kit) in your test package's `testdata/test-tools` directory.

<!--codeinclude-->
[Configure the sandbox provider](../../modules/sbx/examples_test.go) inside_block:configureProvider
<!--/codeinclude-->

- Each test process shares one configuration. Configure every package's test binary, directly or through a shared test helper.
- Each call applies all options atomically. Invalid options leave the previous configuration unchanged. Input slices and maps are copied.
- Explicit settings override environment variables, which are read at initialization. Overridden environment values are not used or validated.
- Once initialization begins, further calls return `sbx.ErrProviderStarted`, including after failure or cleanup. Check this with `errors.Is`.

### Provider Options

Pass the following functional options to `sbx.Configure` or `(*sbx.Provider).Configure`. They configure the sandbox; containers running inside it use their usual container customizers.

#### WithBinary

- Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

`WithBinary(binary string)` sets the sbx executable path or name, overriding `TESTCONTAINERS_SBX_BINARY`. The default is `sbx` on `PATH`. The value must be nonempty; the executable is resolved at startup. Later values replace earlier ones.

<!--codeinclude-->
[WithBinary](../../modules/sbx/examples_test.go) inside_block:withBinary
<!--/codeinclude-->

#### WithWorkspace

- Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

`WithWorkspace(path string)` sets the sandbox workspace, overriding `TESTCONTAINERS_SBX_WORKSPACE`. The default is the process working directory. The value must be nonempty and name an existing directory at startup. Relative paths are resolved against the process working directory at startup. Later values replace earlier ones.

<!--codeinclude-->
[WithWorkspace](../../modules/sbx/examples_test.go) inside_block:withWorkspace
<!--/codeinclude-->

#### WithBindRoots

- Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

`WithBindRoots(paths ...string)` replaces the additional allowed host bind directories, overriding `TESTCONTAINERS_SBX_BIND_ROOTS` and earlier `WithBindRoots` calls. Every path must be absolute and name an existing directory at startup. The environment variable separates paths with the OS path-list separator (`:` on macOS/Linux).

By default, only the workspace is allowed. Call `WithBindRoots()` to clear inherited extra roots; the workspace remains allowed. See [host bind mounts](../system_requirements/using_sbx.md#host-bind-mounts) for symlink restrictions.

<!--codeinclude-->
[WithBindRoots](../../modules/sbx/examples_test.go) inside_block:withBindRoots
<!--/codeinclude-->

#### WithStartupTimeout

- Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

`WithStartupTimeout(timeout time.Duration)` sets the timeout for sandbox initialization, including kit installation, overriding `TESTCONTAINERS_SBX_TIMEOUT`. The default is `5*time.Minute`. The duration must be positive. Later values replace earlier ones.

<!--codeinclude-->
[WithStartupTimeout](../../modules/sbx/examples_test.go) inside_block:withStartupTimeout
<!--/codeinclude-->

#### WithAppName

- Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

`WithAppName(name string)` sets the CLI namespace for every sbx command, overriding `TESTCONTAINERS_SBX_APP_NAME`. Names accept up to 20 ASCII letters, digits, hyphens, and underscores. Later values replace earlier ones.

For a named namespace, the provider reads the socket from `sbx --app-name <name> daemon status --format json` and connects the SDK to that daemon. If discovery fails, the provider keeps using the named CLI namespace.

The default is the CLI's default namespace. Call `WithAppName("")` to clear an inherited namespace. Authenticate the chosen namespace before running tests, for example with `sbx --app-name tc-tests login`.

<!--codeinclude-->
[WithAppName](../../modules/sbx/examples_test.go) inside_block:withAppName
<!--/codeinclude-->

#### WithKits

- Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

`WithKits(refs ...string)` appends mixin references to the sandbox creation request. No additional kits are installed by default; the required `sbx/docker-tcp:latest` kit is always included. References can be OCI images, local directories, or Git sources. Relative paths resolve against the process working directory at startup, independently of `WithWorkspace`.

This example requires the [local example kit](#local-example-kit). Replace the path if you save it elsewhere.

<!--codeinclude-->
[WithKits](../../modules/sbx/examples_test.go) inside_block:withKits
<!--/codeinclude-->

Use version tags or digests for reproducible published kits. sbx validates duplicate names, dependencies, and compatibility, and determines installation order. Include any required dependency kits explicitly. Source policies and credentials must permit unattended use. See [Use kits](https://docs.docker.com/ai/sandboxes/customize/use-kits/) for source formats and composition rules.

Kits customize the sandbox environment; installed tools do not automatically appear inside child containers. V3 kits are chosen at creation and cannot be added with `sbx kit add` afterward. Use a separate test process for a different kit combination. Creation errors retain the diagnostic from the SDK or CLI.

#### WithKitArgs

- Since <a href="https://github.com/testcontainers/testcontainers-go/releases/tag/v0.45.0"><span class="tc-version">:material-tag: v0.45.0</span></a>

`WithKitArgs(args map[string]string)` merges kit arguments, with later values overriding earlier values for the same key. By default, no arguments are supplied. An unqualified key applies to every selected kit declaring it; `kit-handle.name` targets one kit. Empty values are allowed. sbx validates declared arguments and their values.

<!--codeinclude-->
[WithKitArgs](../../modules/sbx/examples_test.go) inside_block:withKitArgs
<!--/codeinclude-->

Arguments are plain text stored by sbx. Use sbx credentials for secrets.

## Local example kit

The configuration examples use a local v3 mixin that is not installed with the Go module. Save the following file as `testdata/test-tools/test-tools.yaml` relative to the directory containing your test package. `go test` runs each package's tests from that package's directory, so `./testdata/test-tools` resolves there. If you store the kit elsewhere, update the `WithKits` path accordingly.

<!--codeinclude-->
[test-tools.yaml](../../modules/sbx/testdata/test-tools/test-tools.yaml)
<!--/codeinclude-->

Local kit builds must be available and allowed by your sbx configuration. The `test-tools.mode` argument sets the contents of `/usr/share/testcontainers/kit-mode` inside the sandbox.

Building a local kit also requires a Buildx builder that supports OCI exports.
If the default Docker driver does not support them, select a container-based builder:

```shell
docker buildx create --driver docker-container --use
```

## Cleanup in TestMain

Call `sbx.Cleanup` after `m.Run()` and retry once after a short pause if cleanup fails. Use a fresh, bounded context for each attempt. If both attempts fail, report the final error and exit with a nonzero code, preserving any existing test failure code. A named import of `sbx` for `Cleanup` also registers the provider, so a blank import is unnecessary in the same test binary.

```go
package mypackage_test

import (
    "context"
    "fmt"
    "os"
    "testing"
    "time"

    sbx "github.com/testcontainers/testcontainers-go/modules/sbx"
)

func TestMain(m *testing.M) {
    code := m.Run()

    var cleanupErr error
    for attempt := range 2 {
        if attempt > 0 {
            time.Sleep(time.Second)
        }
        ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
        cleanupErr = sbx.Cleanup(ctx)
        cancel()
        if cleanupErr == nil {
            break
        }
    }
    if cleanupErr != nil {
        fmt.Fprintf(os.Stderr, "sbx cleanup: %v\n", cleanupErr)
        if code == 0 {
            code = 1
        }
    }
    os.Exit(code)
}
```

`Cleanup` removes the sandbox owned by this process and is safe to call when it was never started. If removal fails, it returns an error and can be retried; report that error so the run does not appear successful. Process termination before `TestMain` reaches cleanup can leave a sandbox behind.

If the SDK loses the create response or cannot decode it, the daemon may still have accepted the request. Cleanup looks up the sandbox by its generated name and verifies the provider's ownership label before deleting it. A lookup can fail while creation is still in progress and return `resolve uncertain sandbox creation`. The example retries before exiting. Retries can keep returning errors indefinitely if the name remains absent or ownership cannot be verified.

## Runtime behavior

The provider exposes container TCP and UDP ports on `127.0.0.1`. `Host()` and `MappedPort()` return the local endpoint. A requested host port remains the same while its container runs. Stopping a container releases its forwarding; restarting tries to reclaim that same port and returns an error if another process took it. A fixed port already in use fails when the container is created.

Host bind sources must be existing absolute files or directories within the workspace or a configured bind root. Additional roots must be existing absolute directories. An empty setting adds no roots; empty list entries, relative paths, missing paths, and nondirectories fail configuration. The provider resolves root symlinks at initialization and retains their configured aliases, including macOS `/var` paths that resolve under `/private/var`.

For an authorized source outside the workspace, the provider asks `sbx` to mount only the requested source, preserving its configured path spelling and read-only setting. See [host bind mounts](../system_requirements/using_sbx.md#host-bind-mounts) for configuration and symlink restrictions. A bind of `/var/run/docker.sock` uses the sandbox's Docker socket, including for Ryuk. Other host sockets are unsupported. Named volumes live in the sandbox's Docker daemon.

For Compose, use the native `NewDockerCompose` or `NewDockerComposeWith` API. Its Docker client uses the selected sbx endpoint. The legacy shell based `NewLocalDockerCompose` API rejects sbx.

Current port support is local IPv4 TCP/UDP. IPv6 and arbitrary remote host bindings are unsupported, as are Docker `host` and `container` network modes. Published ports requested with `0.0.0.0` are exposed on local loopback only. Automatic Docker restart policies are unsupported because daemon-driven restarts bypass host port reservation; use explicit container start/restart instead. Host bind paths use POSIX syntax; Windows drive-letter binds are rejected.

## Run the provider tests on a host

From the repository root, with a supported `sbx` installation and local VM support:

```shell
./scripts/test-sbx.sh module
./scripts/test-sbx.sh core
./scripts/test-sbx.sh compose
./scripts/test-sbx.sh all
```

For verbose test output, run `GOFLAGS=-v ./scripts/test-sbx.sh module`. The harness preserves `GOFLAGS` for its Go commands.

`module` runs the sbx module suite, including a real nginx lifecycle, mapped port, exec, copy, logs, restart, occupied port test, and an idle-lifetime regression that verifies the sandbox stays running for more than 30 seconds. A separate test process creates a sandbox with the local v3 mixin in `modules/sbx/testdata/test-tools`, verifies its argument-generated file, and runs an ordinary nginx container. This check requires local kit builds to be available and allowed by the host's sbx configuration.

`core` registers sbx in every root-module test package and runs the complete root Go-module `./...` suite, with retries disabled. Optional nested Go modules are separate; the sbx module suite and native Compose checks supplement the core run. The only sbx capability skips are host-network options, host networking, and `container:<id>` networking: sbx manages forwarding for published ports and does not support those network modes.

`compose` runs runtime routing checks and a native Compose nginx smoke test. `all` runs those three modes in sequence, continuing with the remaining stages if one fails.

The harness selects sbx and calls `Cleanup` through `TestMain` for the core and Compose binaries; the module suite has its own `TestMain`. Owned-sandbox cleanup errors fail the test binary. Separately, the core Ryuk orphan test checks that Ryuk removes containers, networks, and volumes from the shared inner daemon after a child process exits. The harness uses a temporary Go workspace for registration and removes its temporary files when done.

The script accepts `TESTCONTAINERS_SBX_BINARY` for a custom CLI, `TESTCONTAINERS_SBX_TIMEOUT` for initialization, an optional `TESTCONTAINERS_SBX_APP_NAME` for CLI scoping, and `TESTCONTAINERS_SBX_GO_TEST_TIMEOUT` for the `go test` timeout (default `30m`). It sets `TESTCONTAINERS_SBX_WORKSPACE` to the repository root and enables the real integration tests. By default it uses the credentials from ordinary `sbx login`; unique sandbox names identify resources owned by each test process. If you explicitly set `TESTCONTAINERS_SBX_APP_NAME`, first sign in to that separate CLI namespace with `sbx --app-name <name> login`, then use the same name for the test command. The `--app-name` suffix accepts letters, digits, hyphens, and underscores, with a 20-character limit. For example:

```shell
TESTCONTAINERS_SBX_TIMEOUT=8m TESTCONTAINERS_SBX_GO_TEST_TIMEOUT=45m ./scripts/test-sbx.sh all
```

CI runs the same `all` mode on Ubuntu 24.04 with Go `1.27.x` when sbx, core runtime, Compose, or sbx CI files change. The shared Go test workflow installs sbx through the existing per-module dependency hook, selecting `modules/sbx` for this runtime. A machine without working sandbox virtualization cannot run these real tests.

CI uses the organization secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`; the caller passes both explicitly to the shared Go test workflow. The account and token must be accepted by `sbx login --username <username> --password-stdin` and satisfy applicable sbx organization policy. Login, tests, and final logout use a unique CLI namespace derived from the workflow run, attempt, and Go matrix leg. Missing credentials fail trusted runs before installation; whitespace-only credentials fail login validation.

The authenticated integration job runs for relevant pushes to `main` and same-repository pull requests. Fork pull requests run normal unit and lint checks without live sbx or its secrets. The final CI gate uses the same trust condition. Login stores credentials for subsequent sbx operations, so limiting the token's environment to the login step does not make it safe to run untrusted code afterward. Host test commands continue to use ordinary `sbx login` unless an explicit namespace is supplied.
