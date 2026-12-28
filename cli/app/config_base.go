package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/fatih/color"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/env"
	"golang.org/x/mod/module"
)

var (
	ErrAppNameNotSet       = errors.New("APP_NAME is not set in .env: it must be the module path of the project, as in go.mod")
	ErrUnsupportedDatabase = errors.New("unsupported database: set DATABASE_TYPE in .env to postgres, mysql or mariadb")
)

// projectConfig is what the CLI reads from the project's .env: only the
// variables its commands use. The other settings belong to the app, which
// checks them at startup, so a mistake in one of them (such as a Redis
// timeout without a unit) does not stop the CLI.
type projectConfig struct {
	// AppName is the module path of the project, used in the imports of the
	// generated code.
	AppName string
	// Database is where the migrations run.
	Database database.Settings
}

// readProjectConfig reads the project's configuration from the environment.
func readProjectConfig() (*projectConfig, error) {
	cfg := &projectConfig{
		AppName: env.Get("APP_NAME"),
		Database: database.Settings{
			Type:     strings.ToLower(env.Get("DATABASE_TYPE")),
			Host:     env.Get("DATABASE_HOST"),
			Port:     env.Get("DATABASE_PORT"),
			User:     env.Get("DATABASE_USER"),
			Password: env.Get("DATABASE_PASS"),
			Name:     env.Get("DATABASE_NAME"),
			SSLMode:  env.Get("DATABASE_SSL_MODE"),
		},
	}

	if cfg.AppName == "" {
		return nil, ErrAppNameNotSet
	}
	if err := module.CheckImportPath(cfg.AppName); err != nil {
		return nil, fmt.Errorf("APP_NAME in .env is not a valid module path: %w", err)
	}

	return cfg, nil
}

// LoadConfig loads the project's .env into the environment and reads the
// configuration the CLI uses from it. A variable already set in the
// environment keeps its value.
func (cli *ShipwaveCli) LoadConfig() error {
	color.Yellow("loading project configurations")
	if err := cli.loadDotEnv(); err != nil {
		color.Red("error: %v", err)
		return err
	}
	cfg, err := readProjectConfig()
	if err != nil {
		color.Red("error: %v", err)
		return err
	}
	cli.config = cfg
	color.Green("done!")

	return nil
}

func (cli *ShipwaveCli) loadDotEnv() error {
	color.Yellow("loading env vars from .env file")
	err := env.Load(filepath.Join(cli.RootPath, ".env"))
	if err != nil {
		color.Red("error: %v", err)
		return err
	}
	color.Green("done!")

	return nil
}
