package app

import (
	"fmt"

	"github.com/iancoleman/strcase"
	"github.com/tiagocosta/shipwave/cli/templates"
)

func (cli *ShipwaveCli) createEntityDomain(name string) error {
	templateFolderPath := "internal/domain"

	domainName := cli.plur.Singular(name)

	data := templates.TemplateData{
		AppName:    cli.GetAppName(),
		EntityName: domainName,
	}

	fileName := fmt.Sprintf("%s.%s", strcase.ToSnake(domainName), "go")
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "base_domain.go.tmpl", fileName, data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "pagination.go.tmpl", "pagination.go", data, templates.SkipIfExists()); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createEntityModel(name string) error {
	templateFolderPath := "internal/framework/models"

	modelName := cli.plur.Singular(name)

	data := templates.TemplateData{
		AppName:    cli.GetAppName(),
		EntityName: modelName,
	}

	fileName := fmt.Sprintf("%s.%s", strcase.ToSnake(modelName), "go")
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "base_model.go.tmpl", fileName, data); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createEntityGormRepo(name string) error {
	templateFolderPath := "internal/framework/repository/gorm"

	domainName := cli.plur.Singular(name)

	data := templates.TemplateData{
		AppName:    cli.GetAppName(),
		EntityName: domainName,
	}

	fileName := fmt.Sprintf("%s_repository.%s", strcase.ToSnake(domainName), "go")
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "base_gorm_repository.go.tmpl", fileName, data); err != nil {
		return err
	}

	if err := cli.createTransactorFiles(); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createEntitySqlRepo(name string) error {
	templateFolderPath := "internal/framework/repository/sql"

	domainName := cli.plur.Singular(name)

	data := templates.TemplateData{
		AppName:    cli.GetAppName(),
		EntityName: domainName,
	}

	fileName := fmt.Sprintf("%s_repository.%s", strcase.ToSnake(domainName), "go")
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "base_sql_repository.go.tmpl", fileName, data); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createEntityMockRepo(name string) error {
	templateFolderPath := "internal/mocks"

	domainName := cli.plur.Singular(name)

	data := templates.TemplateData{
		AppName:    cli.GetAppName(),
		EntityName: domainName,
	}

	fileName := fmt.Sprintf("%s_repository.%s", strcase.ToSnake(domainName), "go")
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "base_repository.go.tmpl", fileName, data); err != nil {
		return err
	}

	return nil
}

// createEntityUseCases renders the usecases of the entity (create, get, list,
// update and delete) in one file, <entity>.go, with their tests.
func (cli *ShipwaveCli) createEntityUseCases(name string) error {
	return cli.createEntityFiles(name, "internal/usecase")
}

// createEntityHandlers renders the handler of the entity, one method per route
// of its CRUD, in <entity>.go, with its tests.
func (cli *ShipwaveCli) createEntityHandlers(name string) error {
	return cli.createEntityFiles(name, "internal/framework/http/handlers")
}

// createEntityFiles renders entity.go and entity_test.go of folder as the
// files of the entity, and pagination.go, which the listings share, unless
// the project has it.
func (cli *ShipwaveCli) createEntityFiles(name, folder string) error {
	domainName := cli.plur.Singular(name)
	data := templates.TemplateData{
		AppName:    cli.GetAppName(),
		EntityName: domainName,
	}

	file := strcase.ToSnake(domainName)
	if err := templates.CreateFileFromTemplate(cli.RootPath, folder, "entity.go.tmpl", file+".go", data); err != nil {
		return err
	}
	if err := templates.CreateFileFromTemplate(cli.RootPath, folder, "entity_test.go.tmpl", file+"_test.go", data); err != nil {
		return err
	}
	return templates.CreateFileFromTemplate(cli.RootPath, folder, "pagination.go.tmpl", "pagination.go", data, templates.SkipIfExists())
}
