package app

import "github.com/tiagocosta/shipwave/cli/templates"

func (cli *ShipwaveCli) createDomainErrFile() error {
	templateFolderPath := "internal/domain"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "err_domain.go.tmpl", "err.go", nil); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "err_domain_test.go.tmpl", "err_test.go", nil); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createMiddlewareErrFile() error {
	templateFolderPath := "internal/framework/http/middlewares"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "err_middleware.go.tmpl", "err.go", nil); err != nil {
		return err
	}

	return nil
}
