package migrations

import (
	"errors"
	"fmt"
	"os"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
)

type Migrator struct {
	sourceURL   string
	databaseURL string
}

func NewMigrator(path, dbURL string) *Migrator {
	return &Migrator{
		sourceURL:   fmt.Sprintf("file://%s/migrations", path),
		databaseURL: dbURL,
	}
}

func (mig *Migrator) migration() (*migrate.Migrate, error) {
	m, err := migrate.New(mig.sourceURL, mig.databaseURL)
	if err != nil {
		return nil, fmt.Errorf("error while creating migration: %w", err)
	}

	return m, nil
}

// Up applies the pending migrations. A database with no migration applied
// and a migrations folder with none yet, as in a new project, has nothing to
// apply: Up does nothing, where golang-migrate fails.
func (mig *Migrator) Up() error {
	m, err := mig.migration()
	if err != nil {
		return err
	}
	defer m.Close()

	empty, err := mig.noMigrations()
	if err != nil {
		return err
	}
	if empty {
		_, _, err := m.Version()
		if errors.Is(err, migrate.ErrNilVersion) {
			return nil
		}
		// a database at a version the folder no longer has: Up fails below
		// with the error of golang-migrate
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return nil
}

func (mig *Migrator) DownAll() error {
	m, err := mig.migration()
	if err != nil {
		return err
	}
	defer m.Close()

	if err := m.Down(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}

	return nil
}

func (mig *Migrator) Steps(n int) error {
	m, err := mig.migration()
	if err != nil {
		return err
	}
	defer m.Close()

	if err := m.Steps(n); err != nil {
		return err
	}

	return nil
}

// NilVersion is the version of a database with no migration applied.
const NilVersion = -1

// ForceResult describes what Force did.
type ForceResult struct {
	// Forced is false when the database was not dirty and was left untouched.
	Forced bool
	// DirtyVersion is the version of the migration that failed.
	DirtyVersion int
	// Version is the version the database was forced to: the one before
	// DirtyVersion, or NilVersion when the failed migration was the first one.
	Version int
}

// Force recovers a dirty database, left by a migration that failed halfway.
// It forces the database back to the version before the failed migration, so
// the migration can be fixed and applied again with Up, while the migrations
// that succeeded stay applied. A clean database is left untouched.
//
// The failed migration may have applied part of its changes: undo them by
// hand before running Up again.
func (mig *Migrator) Force() (ForceResult, error) {
	m, err := mig.migration()
	if err != nil {
		return ForceResult{}, err
	}
	defer m.Close()

	version, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return ForceResult{}, nil
	}
	if err != nil {
		return ForceResult{}, fmt.Errorf("error while reading the database version: %w", err)
	}
	if !dirty {
		return ForceResult{}, nil
	}

	prev, err := mig.previousVersion(version)
	if err != nil {
		return ForceResult{}, err
	}

	if err := m.Force(prev); err != nil {
		return ForceResult{}, err
	}

	return ForceResult{Forced: true, DirtyVersion: int(version), Version: prev}, nil
}

// ErrUnknownVersion: no migration of the migrations folder has the version.
var ErrUnknownVersion = errors.New("no migration in the migrations folder has this version")

// ForceVersionResult describes what ForceVersion did.
type ForceVersionResult struct {
	// From is the version the database had, or NilVersion for none.
	From int
	// FromDirty tells whether the database was dirty at From.
	FromDirty bool
	// Version is the version the database was forced to.
	Version int
}

// ForceVersion records version as the version of the database, clean,
// without running any migration: the migrations up to version count as
// applied, and Up applies the later ones. Use it when what the migrations
// do is already in the database, such as tables created before the
// migrations were, or a failed migration finished by hand.
//
// version must be the version of a migration of the migrations folder
// (ErrUnknownVersion otherwise), so a typo does not skip migrations.
func (mig *Migrator) ForceVersion(version uint) (ForceVersionResult, error) {
	if err := mig.checkVersion(version); err != nil {
		return ForceVersionResult{}, err
	}

	m, err := mig.migration()
	if err != nil {
		return ForceVersionResult{}, err
	}
	defer m.Close()

	res := ForceVersionResult{From: NilVersion, Version: int(version)}
	from, dirty, err := m.Version()
	switch {
	case errors.Is(err, migrate.ErrNilVersion):
	case err != nil:
		return ForceVersionResult{}, fmt.Errorf("error while reading the database version: %w", err)
	default:
		res.From, res.FromDirty = int(from), dirty
	}

	if err := m.Force(int(version)); err != nil {
		return ForceVersionResult{}, err
	}

	return res, nil
}

// noMigrations tells whether the migrations folder has no migration.
func (mig *Migrator) noMigrations() (bool, error) {
	src, err := source.Open(mig.sourceURL)
	if err != nil {
		return false, fmt.Errorf("error while opening the migrations source: %w", err)
	}
	defer src.Close()

	_, err = src.First()
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("error while reading the migrations source: %w", err)
	}
	return false, nil
}

// checkVersion returns ErrUnknownVersion when no migration of the migrations
// folder has version.
func (mig *Migrator) checkVersion(version uint) error {
	src, err := source.Open(mig.sourceURL)
	if err != nil {
		return fmt.Errorf("error while opening the migrations source: %w", err)
	}
	defer src.Close()

	r, _, err := src.ReadUp(version)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %d", ErrUnknownVersion, version)
	}
	if err != nil {
		return fmt.Errorf("error while reading the migrations source: %w", err)
	}
	return r.Close()
}

// previousVersion returns the greatest migration version in the migrations
// folder lower than version, or NilVersion when there is none. It also works
// when the failed migration file was removed from the folder.
func (mig *Migrator) previousVersion(version uint) (int, error) {
	src, err := source.Open(mig.sourceURL)
	if err != nil {
		return 0, fmt.Errorf("error while opening the migrations source: %w", err)
	}
	defer src.Close()

	v, err := src.First()
	if errors.Is(err, os.ErrNotExist) {
		return NilVersion, nil
	}
	if err != nil {
		return 0, fmt.Errorf("error while reading the migrations source: %w", err)
	}

	prev := NilVersion
	for v < version {
		prev = int(v)

		next, err := src.Next(v)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("error while reading the migrations source: %w", err)
		}
		v = next
	}

	return prev, nil
}
