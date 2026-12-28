package app

import "github.com/tiagocosta/shipwave/cli/templates"

// createTransactorFiles creates domain.Transactor and its GORM implementation,
// which every GORM repository uses through conn(ctx, db). An entity generated
// in a project that does not have them yet creates them too, so the files are
// skipped when they already exist.
func (cli *ShipwaveCli) createTransactorFiles() error {
	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, "internal/domain", "transactor.go.tmpl", "transactor.go", data, templates.SkipIfExists()); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, "internal/framework/repository/gorm", "transactor.go.tmpl", "transactor.go", data, templates.SkipIfExists()); err != nil {
		return err
	}

	return nil
}
