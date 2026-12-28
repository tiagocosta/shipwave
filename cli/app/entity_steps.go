package app

import (
	"fmt"
	"strings"

	"github.com/iancoleman/strcase"
	"github.com/tiagocosta/shipwave/cli/templates"
)

// EntitySteps is what make entity leaves to do by hand, since the engine and
// the routes are the app's own code: the lines to paste, for the router of
// the project.
type EntitySteps struct {
	// Migration is the command that creates the migration of the table.
	Migration string
	// Wire are the lines that create the handler, in the engine's
	// initHandlers, and Imports the packages they need.
	Wire    []string
	Imports []string
	// Field is the field of the handler in routes.Handlers.
	Field string
	// Routes are the lines that register the routes, in RegisterRoutes.
	Routes []string
	// Protected tells that the project has the auth: the routes go in the
	// protected group, and routes_test.go pins them: RoutesTest are the lines
	// of its protectedRoutes, and Prefix the line of its resourcePrefixes,
	// since they act on more than the authenticated user.
	Protected  bool
	RoutesTest []string
	Prefix     string
}

// EntitySteps returns the steps left after NewEntity(name).
func (cli *ShipwaveCli) EntitySteps(name string) (EntitySteps, error) {
	router, err := cli.httpRouter()
	if err != nil {
		return EntitySteps{}, err
	}

	entity := cli.plur.Singular(name)
	camel := strcase.ToCamel(entity)
	repo := strcase.ToLowerCamel(cli.plur.Plural(entity))
	path := "/" + templates.KebabCasePlural(entity)

	// with tracing, the queries of the repository are spans of their requests
	gormArgs := "app.DB.DBType, app.DB.Pool"
	if cli.usesTracing() {
		gormArgs += ", app.Tracing"
	}

	steps := EntitySteps{
		Migration: fmt.Sprintf("shipwave make migration create_%s_table", templates.SnakeCasePlural(entity)),
		Wire: []string{
			fmt.Sprintf("%s := gormrepo.New%sRepository(gormdb.NewGormDB(%s))", repo, camel, gormArgs),
			fmt.Sprintf("app.Handlers.%s = handlers.New%sHandler(handlers.%sUsecases{", camel, camel, camel),
			fmt.Sprintf("\tCreate: usecase.NewCreate%sUsecase(%s),", camel, repo),
			fmt.Sprintf("\tGet:    usecase.NewGet%sByIDUsecase(%s),", camel, repo),
			fmt.Sprintf("\tList:   usecase.NewList%sUsecase(%s),", camel, repo),
			fmt.Sprintf("\tUpdate: usecase.NewUpdate%sUsecase(%s),", camel, repo),
			fmt.Sprintf("\tDelete: usecase.NewDelete%sUsecase(%s),", camel, repo),
			"})",
		},
		Imports: []string{
			"gormdb " + fmt.Sprintf("%q", cli.GetAppName()+"/internal/framework/database"),
			"gormrepo " + fmt.Sprintf("%q", cli.GetAppName()+"/internal/framework/repository/gorm"),
			fmt.Sprintf("%q", cli.GetAppName()+"/internal/usecase"),
		},
		Field:     fmt.Sprintf("%s *handlers.%sHandler", camel, camel),
		Protected: cli.usesAuth(),
	}

	// without the auth the database is optional (DATABASE_TYPE): the entity
	// is wired only with one
	if !steps.Protected {
		wire := []string{fmt.Sprintf("if app.DB != nil { // the %s need the database", templates.KebabCasePlural(entity))}
		for _, line := range steps.Wire {
			wire = append(wire, "\t"+line)
		}
		steps.Wire = append(wire, "}")
	}

	group := "public"
	if router == "chi" {
		group = "v1"
	}
	if steps.Protected {
		group = "protected"
		steps.Prefix = fmt.Sprintf("APIBasePath + %q,", path)
		for _, route := range []string{"GET " + path, "POST " + path, "GET " + path + "/", "PUT " + path + "/", "DELETE " + path + "/"} {
			method, p, _ := strings.Cut(route, " ")
			line := fmt.Sprintf("%q + APIBasePath + %q", method+" ", p)
			if strings.HasSuffix(p, "/") {
				line += " + idParam"
			}
			steps.RoutesTest = append(steps.RoutesTest, line+",")
		}
	}

	for _, route := range []struct{ method, chi, path, handler string }{
		{"GET", "Get", path, "List"},
		{"POST", "Post", path, "Create"},
		{"GET", "Get", path + "/{id}", "Get"},
		{"PUT", "Put", path + "/{id}", "Update"},
		{"DELETE", "Delete", path + "/{id}", "Delete"},
	} {
		handler := fmt.Sprintf("handlers.%s.%s", camel, route.handler)
		switch router {
		case "chi":
			steps.Routes = append(steps.Routes, fmt.Sprintf("%s.%s(%q, %s)", group, route.chi, route.path, handler))
		case "gin":
			ginPath := path
			if route.path != path {
				ginPath += "/:id"
			}
			steps.Routes = append(steps.Routes, fmt.Sprintf("%s.%s(%q, std(%s))", group, route.method, ginPath, handler))
		default:
			steps.Routes = append(steps.Routes, fmt.Sprintf("%s.%s(%q, %s)", group, route.method, route.path, handler))
		}
	}

	return steps, nil
}
