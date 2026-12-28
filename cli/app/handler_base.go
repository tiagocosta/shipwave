package app

import (
	"fmt"

	"github.com/iancoleman/strcase"
	"github.com/tiagocosta/shipwave/cli/templates"
)

func (cli *ShipwaveCli) createWelcomeHandlerFile() error {
	templateFolderPath := "internal/framework/http/handlers"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "welcome.go.tmpl", "welcome.go", nil); err != nil {
		return err
	}

	return nil
}

// CreateHandlerFile creates a standalone handler skeleton. Entity handlers,
// bound to their usecases, are created by NewEntity.
func (cli *ShipwaveCli) CreateHandlerFile(name string) error {
	templateFolderPath := "internal/framework/http/handlers"
	fileName := fmt.Sprintf("%s.%s", strcase.ToSnake(name), "go")

	data := templates.TemplateData{
		EntityName: name,
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "handler.go.tmpl", fileName, data); err != nil {
		return err
	}

	return nil
}
