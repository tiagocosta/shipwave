package app

import (
	"fmt"
	"time"

	"github.com/tiagocosta/shipwave/cli/templates"
	"github.com/tiagocosta/shipwave/pkg/database"
)

func (cli *ShipwaveCli) CreateMigration(name string) error {
	if err := cli.ensureConfig(); err != nil {
		return err
	}

	return cli.createMigrationFiles("migration", name, nil)
}

// createMigrationFiles renders the up/down pair of templates
// "<templatePrefix>.<dialect>.{up,down}.sql" into the migrations folder.
// Both files share the same version, as golang-migrate requires. data is the
// data of the templates.
func (cli *ShipwaveCli) createMigrationFiles(templatePrefix, name string, data any) error {
	templateFolderPath := "migrations"
	dialect := cli.getMigrationDialect()
	version := time.Now().UnixMicro()

	for _, direction := range []string{"up", "down"} {
		tmplName := fmt.Sprintf("%s.%s.%s.sql", templatePrefix, dialect, direction)
		fileName := fmt.Sprintf("%d_%s.%s.sql", version, name, direction)

		if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, tmplName, fileName, data); err != nil {
			return err
		}
	}

	return nil
}

// getMigrationDialect returns the SQL dialect used to pick migration templates.
// MariaDB shares the MySQL templates.
func (cli *ShipwaveCli) getMigrationDialect() string {
	if cli.GetDBType() == database.MariaDB {
		return database.Mysql
	}
	return cli.GetDBType()
}
