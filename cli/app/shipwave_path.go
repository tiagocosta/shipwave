package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

// ShipwaveModule is the module path of the Shipwave framework that generated projects import.
const ShipwaveModule = "github.com/tiagocosta/shipwave"

var ErrInvalidShipwavePath = errors.New("invalid shipwave path: it must be the folder of a local " + ShipwaveModule + " module, with its go.mod")

// NewAppOption customizes NewApp.
type NewAppOption func(*newAppOptions)

type newAppOptions struct {
	shipwavePath string
	router       string
	grpc         bool
	messaging    bool
	tracing      bool
	metrics      bool
}

// WithShipwavePath makes the new project use the Shipwave framework from a local
// folder, through a replace directive added to go.mod right after "go mod init",
// so "go mod tidy" resolves the local code. A relative path is relative to
// RootPath, the folder where the project is created. It is meant for working
// on the framework and the templates.
func WithShipwavePath(path string) NewAppOption {
	return func(o *newAppOptions) { o.shipwavePath = path }
}

// resolveShipwavePath returns the absolute path of a local Shipwave module, checking
// that its go.mod declares ShipwaveModule. A relative path is resolved against base.
func resolveShipwavePath(base, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	path = filepath.Clean(path)

	data, err := os.ReadFile(filepath.Join(path, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidShipwavePath, err)
	}

	if module := modfile.ModulePath(data); module != ShipwaveModule {
		return "", fmt.Errorf("%w: %s declares module %q", ErrInvalidShipwavePath, filepath.Join(path, "go.mod"), module)
	}

	return path, nil
}

// replaceShipwaveModule points the project's go.mod to a local Shipwave module.
func (cli *ShipwaveCli) replaceShipwaveModule(shipwavePath string) error {
	return cli.runGoCommand("mod", "edit", "-replace", ShipwaveModule+"="+shipwavePath)
}
