package app

import "github.com/tiagocosta/shipwave/cli/templates"

// createHttpRoutesFile creates the routes package for the project's router.
// Its templates are prefixed with the router's name, such as chi_routes.go.tmpl,
// except routes_test.go.tmpl, which is the same for every router.
func (cli *ShipwaveCli) createHttpRoutesFile(full bool) error {
	templateFolderPath := "internal/framework/http/routes"

	router, err := cli.httpRouter()
	if err != nil {
		return err
	}

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
		Full:    full,
		Router:  router,
		Tracing: cli.usesTracing(),
		Metrics: cli.usesMetrics(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, router+"_routes.go.tmpl", "routes.go", data, fullFileOptions(full)...); err != nil {
		return err
	}

	// the router's plumbing (groups, JSON 404/405, adapters) is the same for
	// the basic and the full project: --with-auth keeps the one already there
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, router+"_router.go.tmpl", "router.go", data, templates.SkipIfExists()); err != nil {
		return err
	}
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, router+"_router_test.go.tmpl", "router_test.go", data, templates.SkipIfExists()); err != nil {
		return err
	}

	// the routes test checks the authorization rule of the auth routes
	if full {
		if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "routes_test.go.tmpl", "routes_test.go", data, fullFileOptions(full)...); err != nil {
			return err
		}
	}

	return nil
}
