package app

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/iancoleman/strcase"
	"github.com/tiagocosta/shipwave/cli/templates"
)

// ErrMiddlewareExists is the error of a middleware whose type the project
// already declares, such as AuthMiddleware or RateLimitMiddleware in a
// project with auth: a second one would not compile.
var ErrMiddlewareExists = errors.New("the middleware already exists")

func (cli *ShipwaveCli) CreateMiddleware(name string) error {
	templateFolderPath := "internal/framework/http/middlewares"
	fileName := fmt.Sprintf("%s.%s", strcase.ToSnake(name), "go")

	typeName := strcase.ToCamel(name) + "Middleware"
	if file, err := declaringFile(filepath.Join(cli.RootPath, templateFolderPath), typeName); err != nil {
		return err
	} else if file != "" {
		return fmt.Errorf("%w: %s is declared in %s; pick another name", ErrMiddlewareExists, typeName, filepath.Join(templateFolderPath, file))
	}

	data := templates.TemplateData{
		EntityName: name,
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "base_middleware.go.tmpl", fileName, data); err != nil {
		return err
	}

	return nil
}

// declaringFile returns the Go file of dir, tests left out, that declares
// the type typeName, or "" when none does or dir does not exist.
func declaringFile(dir, typeName string) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			continue // a file that does not parse declares nothing the compiler sees either
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				if spec.(*ast.TypeSpec).Name.Name == typeName {
					return name, nil
				}
			}
		}
	}
	return "", nil
}
