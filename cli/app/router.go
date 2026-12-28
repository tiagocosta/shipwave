package app

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The HTTP routers a project can use. Only the routes package depends on the
// router: the handlers and middlewares are net/http ones.
const (
	RouterStd = "std" // http.ServeMux, from the standard library
	RouterChi = "chi" // github.com/go-chi/chi/v5
	RouterGin = "gin" // github.com/gin-gonic/gin
)

// Routers are the routers "shipwave new --router" accepts. The first one is the default.
var Routers = []string{RouterStd, RouterChi, RouterGin}

var ErrInvalidRouter = errors.New("invalid router")

// routerImports are the imports of the routes package that tell a router apart.
var routerImports = map[string]string{
	"github.com/go-chi/chi/v5": RouterChi,
	"github.com/gin-gonic/gin": RouterGin,
}

// routerFile is the file of the routes package that holds the router's
// plumbing, whose imports tell the router of a project.
var routerFile = filepath.Join("internal", "framework", "http", "routes", "router.go")

// ParseRouter validates the name of a router, case ignored. An empty name is
// the default router.
func ParseRouter(name string) (string, error) {
	router := strings.ToLower(strings.TrimSpace(name))
	if router == "" {
		return Routers[0], nil
	}

	if slices.Contains(Routers, router) {
		return router, nil
	}

	return "", fmt.Errorf("%w %q: use %s", ErrInvalidRouter, name, strings.Join(Routers, ", "))
}

// WithRouter makes the new project use one of the Routers, std by default.
func WithRouter(name string) NewAppOption {
	return func(o *newAppOptions) { o.router = name }
}

// httpRouter returns the router of the project: the one given to NewApp, or,
// for a project created by an earlier command, the one its router.go imports.
func (cli *ShipwaveCli) httpRouter() (string, error) {
	if cli.router != "" {
		return cli.router, nil
	}

	router, err := detectRouter(cli.RootPath)
	if err != nil {
		return "", err
	}

	cli.router = router
	return router, nil
}

// detectRouter tells the router of the project in root by the imports of its
// router.go. A project without one gets the default router.
func detectRouter(root string) (string, error) {
	path := filepath.Join(root, routerFile)

	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if errors.Is(err, fs.ErrNotExist) {
		return Routers[0], nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to find out the router of the project: %w", err)
	}

	for _, imp := range file.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if router, ok := routerImports[importPath]; ok {
			return router, nil
		}
	}

	return RouterStd, nil
}
