package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/fatih/color"
	"github.com/gertd/go-pluralize"
	"github.com/tiagocosta/shipwave/cli/migrations"
	"golang.org/x/mod/module"
)

var (
	ErrFailedToStartShipwaveCli = errors.New("failed to start Shipwave CLI application")
	ErrConfigNotLoaded          = errors.New("failed to load the project configuration from the .env file of the current folder (run shipwave in the project's root folder)")
	ErrInvalidAppName           = errors.New("invalid project name")
	ErrProjectExists            = errors.New("the project folder already exists and is not empty")
	ErrAuthMigrations           = errors.New("the auth files were generated, but the auth migrations could not be applied; start the database (e.g. docker compose up -d) and run 'shipwave migrate up'")
)

type ShipwaveCli struct {
	RootPath string
	Version  string
	Migrator *migrations.Migrator
	config   *projectConfig
	plur     *pluralize.Client
	// router is the HTTP router of the project; see httpRouter
	router string
	// grpc tells whether the project serves and calls gRPC; see usesGRPC
	grpc *bool
	// messaging tells whether the project publishes events through RabbitMQ;
	// see usesMessaging
	messaging *bool
	// tracing tells whether the project traces its requests with
	// OpenTelemetry; see usesTracing
	tracing *bool
	// metrics tells whether the project measures its requests with
	// OpenTelemetry; see usesMetrics
	metrics *bool
}

func NewShipwaveCli() *ShipwaveCli {
	cli := ShipwaveCli{}
	cli.Version = buildVersion()

	cli.plur = pluralize.NewClient()

	path, err := os.Getwd()
	if err != nil {
		cli.ExitGracefully(ErrFailedToStartShipwaveCli)
	}

	cli.RootPath = path

	return &cli

}

// ParseAppName validates the name given to "shipwave new", which must be a
// valid Go module path, and returns it lowercased as appFullName, along with
// its last element as appName: the folder created for the project.
func ParseAppName(name string) (appFullName, appName string, err error) {
	appFullName = strings.ToLower(strings.TrimSpace(name))
	if err := module.CheckImportPath(appFullName); err != nil {
		return "", "", fmt.Errorf("%w %q: %w", ErrInvalidAppName, name, err)
	}

	return appFullName, path.Base(appFullName), nil
}

// NewApp creates a project in the appName folder, inside RootPath.
// appFullName and appName are the values returned by ParseAppName.
// The folder must not exist yet, or be empty, so no project is overwritten.
func (cli *ShipwaveCli) NewApp(appFullName, appName string, opts ...NewAppOption) error {
	var options newAppOptions
	for _, opt := range opts {
		opt(&options)
	}

	wantFull, wantName, err := ParseAppName(appFullName)
	if err != nil {
		return err
	}
	if wantFull != appFullName || wantName != appName {
		return fmt.Errorf("%w: expected %q in folder %q, got %q in folder %q", ErrInvalidAppName, wantFull, wantName, appFullName, appName)
	}

	router, err := ParseRouter(options.router)
	if err != nil {
		return err
	}

	root := filepath.Join(cli.RootPath, appName)
	if err := checkProjectFolder(root); err != nil {
		return err
	}

	shipwavePath := ""
	if options.shipwavePath != "" {
		if shipwavePath, err = resolveShipwavePath(cli.RootPath, options.shipwavePath); err != nil {
			return err
		}
	}
	cli.RootPath = root
	cli.router = router
	cli.grpc = &options.grpc
	cli.messaging = &options.messaging
	cli.tracing = &options.tracing
	cli.metrics = &options.metrics

	if err := cli.createProjectStructure(projectFolders(options.grpc, options.messaging)); err != nil {
		return err
	}

	if err := cli.createDotEnvFile(appFullName, appName); err != nil {
		return err
	}

	if err := cli.createGitignoreFile(); err != nil {
		return err
	}

	if err := cli.createDockerComposeFile(appName); err != nil {
		return err
	}

	if err := cli.createDockerFiles(appName); err != nil {
		return err
	}

	if err := cli.createCIFile(appName); err != nil {
		return err
	}

	if err := cli.createK8sFiles(appFullName, appName); err != nil {
		return err
	}

	if err := cli.createLoadtestFiles(appName, false); err != nil {
		return err
	}

	if err := cli.createMakefileFile(appFullName, appName, false); err != nil {
		return err
	}

	if err := cli.LoadConfig(); err != nil {
		return err
	}

	if err := cli.createMainFile(false); err != nil {
		return err
	}

	if err := cli.createDomainErrFile(); err != nil {
		return err
	}

	if err := cli.createMiddlewareErrFile(); err != nil {
		return err
	}

	if err := cli.createWelcomeHandlerFile(); err != nil {
		return err
	}

	if err := cli.createHttpHandlerResponseFile(); err != nil {
		return err
	}

	// the probes: /livez and /readyz
	if err := cli.createHttpHandlersHealthCheckFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createHttpRoutesFile(false); err != nil {
		return err
	}

	if err := cli.createConfigFiles(false); err != nil {
		return err
	}

	if err := cli.createServerFiles(); err != nil {
		return err
	}

	if err := cli.createMessagingFiles(); err != nil {
		return err
	}

	if err := cli.createTracingFiles(false); err != nil {
		return err
	}

	if err := cli.createMetricsFiles(false); err != nil {
		return err
	}

	if err := cli.createEngineFile(false); err != nil {
		return err
	}

	if err := cli.runGoModInit(appFullName); err != nil {
		return err
	}

	if shipwavePath != "" {
		if err := cli.replaceShipwaveModule(shipwavePath); err != nil {
			return err
		}
	}

	color.Yellow("resolving the dependencies (go mod tidy)")
	// main prints the error
	if err := cli.RunGoModTidy(); err != nil {
		return err
	}
	color.Green("done!")

	return nil
}

// checkProjectFolder accepts a project folder that does not exist yet or is empty.
func checkProjectFolder(root string) error {
	info, err := os.Stat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s", ErrProjectExists, root)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%w: %s", ErrProjectExists, root)
	}

	return nil
}

func (cli *ShipwaveCli) NewEntity(entityName string) error {
	if err := cli.ensureConfig(); err != nil {
		return err
	}

	if err := cli.createEntityDomain(entityName); err != nil {
		return err
	}

	color.Green("domain entity created")

	if err := cli.createEntityModel(entityName); err != nil {
		return err
	}

	color.Green("model entity created")

	// the GORM repository runs on the database of the pool
	if err := cli.createDatabaseFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createEntityGormRepo(entityName); err != nil {
		return err
	}

	color.Green("gorm repository created")

	if err := cli.createEntitySqlRepo(entityName); err != nil {
		return err
	}

	color.Green("sql repository created")

	if err := cli.createEntityMockRepo(entityName); err != nil {
		return err
	}

	color.Green("mock repository created")

	if err := cli.createEntityUseCases(entityName); err != nil {
		return err
	}

	color.Green("basic usecases created")

	if err := cli.createEntityHandlers(entityName); err != nil {
		return err
	}

	if err := cli.createHttpHandlerResponseFile(); err != nil {
		return err
	}

	color.Green("basic handlers created")
	return nil
}

// WithAuth adds the auth structure to the project. The files are generated
// first and the auth migrations are applied last, so a database that is not
// running yet leaves the project complete and only the migrations pending.
func (cli *ShipwaveCli) WithAuth() error {
	if err := cli.ensureConfig(); err != nil {
		return err
	}

	if err := cli.createAuthMigrations(); err != nil {
		return err
	}

	if err := cli.createMainFile(true); err != nil {
		return err
	}

	if err := cli.createMakefileFile(cli.GetAppName(), path.Base(cli.GetAppName()), true); err != nil {
		return err
	}

	if err := cli.createLoadtestFiles(path.Base(cli.GetAppName()), true); err != nil {
		return err
	}

	if err := cli.createAuthDomainFiles(); err != nil {
		return err
	}

	if err := cli.createAuthFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createAuthUsecaseFiles(); err != nil {
		return err
	}

	if err := cli.createAuthMocksFiles(); err != nil {
		return err
	}

	// the auth files import new dependencies
	if err := cli.RunGoModTidy(); err != nil {
		return err
	}

	if err := cli.InitMigrator(); err != nil {
		return err
	}

	if err := cli.ExecuteUpMigrations(); err != nil {
		return fmt.Errorf("%w: %w", ErrAuthMigrations, err)
	}

	return nil
}

// ensureConfig loads the project configuration from the .env file in RootPath,
// unless it is already loaded.
func (cli *ShipwaveCli) ensureConfig() error {
	if cli.config != nil {
		return nil
	}

	if err := cli.LoadConfig(); err != nil {
		return fmt.Errorf("%w: %w", ErrConfigNotLoaded, err)
	}

	return nil
}

// GetAppName returns the app name from the loaded configuration, or "" when
// the configuration is not loaded.
func (cli *ShipwaveCli) GetAppName() string {
	if cli.config == nil {
		return ""
	}
	return cli.config.AppName
}

// GetDBType returns the database type from the loaded configuration, or ""
// when the configuration is not loaded.
func (cli *ShipwaveCli) GetDBType() string {
	if cli.config == nil {
		return ""
	}
	return cli.config.Database.Type
}

func (cli *ShipwaveCli) ExitGracefully(err error, msg ...string) {
	message := ""
	if len(msg) > 0 {
		message = msg[0]
	}

	if err != nil {
		color.Red("\nError: %v\n", err)
		if len(message) > 0 {
			color.Yellow(message)
		}
		os.Exit(1)
	}

	if len(message) > 0 {
		color.Yellow(message)
	} else {
		color.Green("Finished!")
	}

	os.Exit(0)
}
