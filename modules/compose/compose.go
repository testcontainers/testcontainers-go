package compose

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
	"github.com/google/uuid"
	mobyclient "github.com/moby/moby/client"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/internal/core"
	"github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	envProjectName = "COMPOSE_PROJECT_NAME"
	envComposeFile = "COMPOSE_FILE"
)

var ErrNoStackConfigured = errors.New("no stack files configured")

type composeStackOptions struct {
	Identifier     string
	Paths          []string
	temporaryPaths map[string]bool
	Logger         log.Logger
	Profiles       []string
}

type ComposeStackOption interface {
	applyToComposeStack(o *composeStackOptions) error
}

type stackUpOptions struct {
	LogConsumers []LogConsumer
	// Services defines the services user interacts with
	Services []string
	// Remove legacy containers for services that are not defined in the project
	RemoveOrphans bool
	// Wait won't return until containers reached the running|healthy state
	Wait bool
	// Recreate define the strategy to apply on existing containers
	Recreate string
	// RecreateDependencies define the strategy to apply on dependencies services
	RecreateDependencies string
	// Project is the compose project used to define this app. Might be nil if user ran command just with project name
	Project *types.Project
}

type StackUpOption interface {
	applyToStackUp(o *stackUpOptions)
}

type stackDownOptions struct {
	api.DownOptions
}

type StackDownOption interface {
	applyToStackDown(do *stackDownOptions)
}

// ComposeStack defines operations that can be applied to a parsed compose stack
type ComposeStack interface {
	Up(ctx context.Context, opts ...StackUpOption) error
	Down(ctx context.Context, opts ...StackDownOption) error
	Services() []string
	WaitForService(s string, strategy wait.Strategy) ComposeStack
	WithEnv(m map[string]string) ComposeStack
	WithOsEnv() ComposeStack
	ServiceContainer(ctx context.Context, svcName string) (*testcontainers.DockerContainer, error)
}

// Deprecated: DockerComposer is the old shell escape based API
// use ComposeStack instead
// DockerComposer defines the contract for running Docker Compose
type DockerComposer interface {
	Down() ExecError
	Invoke() ExecError
	WaitForService(string, wait.Strategy) DockerComposer
	WithCommand([]string) DockerComposer
	WithEnv(map[string]string) DockerComposer
	WithExposedService(string, int, wait.Strategy) DockerComposer
}

type waitService struct {
	service       string
	publishedPort int
}

// WithRecreate defines the strategy to apply on existing containers. If any other value than
// api.RecreateNever, api.RecreateForce or api.RecreateDiverged is provided, the default value
// api.RecreateForce will be used.
func WithRecreate(recreate string) StackUpOption {
	return Recreate(recreate)
}

// WithRecreateDependencies defines the strategy to apply on container dependencies. If any other value than
// api.RecreateNever, api.RecreateForce or api.RecreateDiverged is provided, the default value
// api.RecreateForce will be used.
func WithRecreateDependencies(recreate string) StackUpOption {
	return RecreateDependencies(recreate)
}

func WithStackFiles(filePaths ...string) ComposeStackOption {
	return ComposeStackFiles(filePaths)
}

// WithStackReaders supports reading the compose file/s from a reader.
func WithStackReaders(readers ...io.Reader) ComposeStackOption {
	return ComposeStackReaders(readers)
}

// WithProfiles allows to enable/disable services based on the profiles defined in the compose file.
func WithProfiles(profiles ...string) ComposeStackOption {
	return ComposeProfiles(profiles)
}

func NewDockerCompose(filePaths ...string) (*DockerCompose, error) {
	return NewDockerComposeWith(WithStackFiles(filePaths...))
}

func NewDockerComposeWith(opts ...ComposeStackOption) (_ *DockerCompose, err error) {
	composeOptions := composeStackOptions{
		Identifier:     uuid.New().String(),
		temporaryPaths: make(map[string]bool),
		Logger:         log.Default(),
		Profiles:       nil,
	}

	for i := range opts {
		if err := opts[i].applyToComposeStack(&composeOptions); err != nil {
			return nil, fmt.Errorf("apply compose stack option: %w", err)
		}
	}

	if len(composeOptions.Paths) < 1 {
		return nil, ErrNoStackConfigured
	}

	// Resolve the runtime before constructing either Docker client. A managed
	// provider may need to start its endpoint before Docker discovery begins.
	runtimeConfig, err := core.Runtime(context.Background())
	if err != nil {
		return nil, fmt.Errorf("initialize compose runtime: %w", err)
	}

	// The provider client carries testcontainers runtime settings and headers.
	// Compose gets its own CLI client below for Compose-specific operations.
	provider, err := testcontainers.NewDockerProvider(testcontainers.WithLogger(composeOptions.Logger))
	if err != nil {
		return nil, fmt.Errorf("new docker provider: %w", err)
	}

	dockerClient, err := testcontainers.NewDockerClientWithOpts(context.Background())
	if err != nil {
		_ = provider.Close()
		return nil, fmt.Errorf("new docker client: %w", err)
	}
	provider.SetClient(dockerClient)

	// Create Docker CLI for compose service (uses moby/moby client internally)
	clientOptions := &flags.ClientOptions{}
	var cliOptions []command.CLIOption
	if runtimeConfig.DockerHost != "" {
		// Hosts selects the endpoint for CLI metadata and prevents DOCKER_CONTEXT
		// from replacing it. Injecting the client also bypasses host TLS env vars.
		clientOptions.Hosts = []string{runtimeConfig.DockerHost}
		composeClient, clientErr := mobyclient.New(
			mobyclient.WithHost(runtimeConfig.DockerHost),
		)
		if clientErr != nil {
			_ = provider.Close()
			return nil, fmt.Errorf("new managed compose client: %w", clientErr)
		}
		defer func() {
			if err != nil {
				_ = composeClient.Close()
			}
		}()
		cliOptions = append(cliOptions, command.WithAPIClient(composeClient))
	}
	dockerCli, err := command.NewDockerCli(cliOptions...)
	if err != nil {
		_ = provider.Close()
		return nil, fmt.Errorf("new docker cli: %w", err)
	}

	if err = dockerCli.Initialize(clientOptions); err != nil {
		_ = provider.Close()
		return nil, fmt.Errorf("initialize docker cli: %w", err)
	}

	composeService, err := compose.NewComposeService(dockerCli)
	if err != nil {
		_ = provider.Close()
		return nil, fmt.Errorf("new compose service: %w", err)
	}

	composeAPI := &DockerCompose{
		name:             composeOptions.Identifier,
		configs:          composeOptions.Paths,
		temporaryConfigs: composeOptions.temporaryPaths,
		logger:           composeOptions.Logger,
		projectProfiles:  composeOptions.Profiles,
		composeService:   composeService,
		dockerCli:        dockerCli,
		dockerClient:     dockerClient,
		waitStrategies:   make(map[string]wait.Strategy),
		containers:       make(map[string]*testcontainers.DockerContainer),
		networks:         make(map[string]*testcontainers.DockerNetwork),
		sessionID:        testcontainers.SessionID(),
		provider:         provider,
	}

	return composeAPI, nil
}

// Deprecated: NewLocalDockerCompose returns a DockerComposer compatible instance which is superseded
// by ComposeStack use NewDockerCompose instead to get a ComposeStack compatible instance
//
// NewLocalDockerCompose returns an instance of the local Docker Compose, using an
// array of Docker Compose file paths and an identifier for the Compose execution.
//
// It will iterate through the array adding '-f compose-file-path' flags to the local
// Docker Compose execution. The identifier represents the name of the execution,
// which will define the name of the underlying Docker network and the name of the
// running Compose services.
func NewLocalDockerCompose(filePaths []string, identifier string, opts ...LocalDockerComposeOption) *LocalDockerCompose {
	dc := &LocalDockerCompose{
		LocalDockerComposeOptions: &LocalDockerComposeOptions{
			Logger: log.Default(),
		},
	}

	for idx := range opts {
		opts[idx].ApplyToLocalCompose(dc.LocalDockerComposeOptions)
	}

	dc.Executable = "docker"
	if runtime.GOOS == "windows" {
		dc.Executable = "docker.exe"
	}

	dc.composeSubcommand = "compose"
	dc.ComposeFilePaths = filePaths

	// The shell-based API cannot safely forward a managed runtime's endpoint
	// without allowing the subprocess to inherit conflicting Docker settings.
	if core.ConfiguredProviderName() == "sbx" {
		dc.runtimeErr = errors.New("local Docker Compose does not support the sbx runtime; use NewDockerCompose or NewDockerComposeWith")
	} else {
		runtimeConfig, runtimeErr := core.Runtime(context.Background())
		if runtimeErr != nil {
			dc.runtimeErr = fmt.Errorf("initialize local compose runtime: %w", runtimeErr)
		} else if runtimeConfig.Name == "sbx" {
			dc.runtimeErr = errors.New("local Docker Compose does not support the sbx runtime; use NewDockerCompose or NewDockerComposeWith")
		}
	}

	dc.absComposeFilePaths = make([]string, len(filePaths))
	for i, cfp := range dc.ComposeFilePaths {
		abs, _ := filepath.Abs(cfp)
		dc.absComposeFilePaths[i] = abs
	}

	_ = dc.determineVersion()
	_ = dc.validate()

	dc.Identifier = strings.ToLower(identifier)
	dc.waitStrategySupplied = false
	dc.WaitStrategyMap = make(map[waitService]wait.Strategy)

	return dc
}
