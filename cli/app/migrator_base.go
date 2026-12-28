package app

import (
	"errors"
	"fmt"

	"github.com/tiagocosta/shipwave/cli/migrations"
)

var ErrMigratorNotInitialized = errors.New("migrator not initialized")

// InitMigrator loads the project configuration, if needed, and creates the
// migrator for the project's migrations folder, on the database of .env.
func (cli *ShipwaveCli) InitMigrator() error {
	if err := cli.ensureConfig(); err != nil {
		return err
	}

	migrateURL := cli.config.Database.MigrateURL()
	if migrateURL == "" {
		return fmt.Errorf("%w (got %q)", ErrUnsupportedDatabase, cli.config.Database.Type)
	}

	cli.Migrator = migrations.NewMigrator(cli.RootPath, migrateURL)

	return nil
}

func (cli *ShipwaveCli) migrator() (*migrations.Migrator, error) {
	if cli.Migrator == nil {
		return nil, ErrMigratorNotInitialized
	}
	return cli.Migrator, nil
}

func (cli *ShipwaveCli) ExecuteUpMigrations() error {
	m, err := cli.migrator()
	if err != nil {
		return err
	}

	if err := m.Up(); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) ExecuteDownMigrations() error {
	m, err := cli.migrator()
	if err != nil {
		return err
	}

	if err := m.Steps(-1); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) ExecuteDownAllMigrations() error {
	m, err := cli.migrator()
	if err != nil {
		return err
	}

	if err := m.DownAll(); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) ExecuteRollbackMigrations(steps int) error {
	m, err := cli.migrator()
	if err != nil {
		return err
	}

	if err := m.Steps(-steps); err != nil {
		return err
	}

	return nil
}

// ExecuteForceMigrations recovers a dirty database. See migrations.Migrator.Force.
func (cli *ShipwaveCli) ExecuteForceMigrations() (migrations.ForceResult, error) {
	m, err := cli.migrator()
	if err != nil {
		return migrations.ForceResult{}, err
	}

	return m.Force()
}

// ExecuteForceVersionMigrations records version as the version of the
// database, without running migrations. See migrations.Migrator.ForceVersion.
func (cli *ShipwaveCli) ExecuteForceVersionMigrations(version uint) (migrations.ForceVersionResult, error) {
	m, err := cli.migrator()
	if err != nil {
		return migrations.ForceVersionResult{}, err
	}

	return m.ForceVersion(version)
}

func (cli *ShipwaveCli) ResetMigrations() error {
	if err := cli.ExecuteDownAllMigrations(); err != nil {
		return err
	}

	if err := cli.ExecuteUpMigrations(); err != nil {
		return err
	}

	return nil
}
