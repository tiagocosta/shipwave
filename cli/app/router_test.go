package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type routerTestSuite struct {
	suite.Suite
	root string
}

func TestRouterTestSuite(t *testing.T) {
	suite.Run(t, new(routerTestSuite))
}

func (suite *routerTestSuite) SetupTest() {
	suite.root = suite.T().TempDir()
}

// writeRouterFile writes the router.go of a project in suite.root.
func (suite *routerTestSuite) writeRouterFile(content string) {
	path := filepath.Join(suite.root, routerFile)
	suite.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
	suite.Require().NoError(os.WriteFile(path, []byte(content), 0o644))
}

func (suite *routerTestSuite) TestParseRouter() {
	for name, want := range map[string]string{
		"":      RouterStd,
		"std":   RouterStd,
		"chi":   RouterChi,
		"gin":   RouterGin,
		"CHI":   RouterChi,
		" gin ": RouterGin,
	} {
		router, err := ParseRouter(name)

		suite.Require().NoError(err, "%q", name)
		suite.Equal(want, router, "%q", name)
	}
}

func (suite *routerTestSuite) TestParseRouterRejectsUnknownRouters() {
	for _, name := range []string{"echo", "gorilla", "std2", "chi/v5", "net/http"} {
		router, err := ParseRouter(name)

		suite.ErrorIs(err, ErrInvalidRouter, "%q", name)
		suite.Empty(router)
		suite.Contains(err.Error(), `"`+name+`"`)
		suite.Contains(err.Error(), "use std, chi, gin")
	}
}

func (suite *routerTestSuite) TestStdIsTheDefaultRouter() {
	suite.Equal(RouterStd, Routers[0])
}

func (suite *routerTestSuite) TestDetectRouterByTheImportsOfRouterGo() {
	for content, want := range map[string]string{
		"package routes\n\nimport \"net/http\"\n":                                                                 RouterStd,
		"package routes\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/go-chi/chi/v5\"\n)\n":                       RouterChi,
		"package routes\n\nimport (\n\t\"net/http\"\n\n\tchiv5 \"github.com/go-chi/chi/v5\"\n)\n":                 RouterChi,
		"package routes\n\nimport (\n\t\"os\"\n\n\t\"github.com/gin-gonic/gin\"\n)\n":                             RouterGin,
		"package routes\n\nimport \"github.com/go-chi/chi/v5/middleware\"\n":                                      RouterStd,
		"package routes\n\nimport \"github.com/acme/shop/internal/framework/http/handlers\"\n":                    RouterStd,
		"package routes\n\nimport (\n\t\"github.com/gin-gonic/gin/binding\"\n\t\"github.com/gin-gonic/gin\"\n)\n": RouterGin,
	} {
		suite.writeRouterFile(content)

		router, err := detectRouter(suite.root)

		suite.Require().NoError(err, content)
		suite.Equal(want, router, content)
	}
}

func (suite *routerTestSuite) TestDetectRouterWithoutRouterGo() {
	router, err := detectRouter(suite.root)

	suite.Require().NoError(err)
	suite.Equal(RouterStd, router)
}

func (suite *routerTestSuite) TestDetectRouterRejectsAnUnreadableRouterGo() {
	suite.writeRouterFile("this is not Go")

	router, err := detectRouter(suite.root)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "failed to find out the router of the project")
	suite.Empty(router)
}

func (suite *routerTestSuite) TestHttpRouterPrefersTheRouterGivenToNewApp() {
	suite.writeRouterFile("package routes\n\nimport \"github.com/go-chi/chi/v5\"\n")
	cli := &ShipwaveCli{RootPath: suite.root, router: RouterGin}

	router, err := cli.httpRouter()

	suite.Require().NoError(err)
	suite.Equal(RouterGin, router)
}

func (suite *routerTestSuite) TestHttpRouterDetectsTheRouterOfAnExistingProject() {
	suite.writeRouterFile("package routes\n\nimport \"github.com/go-chi/chi/v5\"\n")
	cli := &ShipwaveCli{RootPath: suite.root}

	router, err := cli.httpRouter()

	suite.Require().NoError(err)
	suite.Equal(RouterChi, router)
	suite.Equal(RouterChi, cli.router, "the router is detected once")
}

func (suite *routerTestSuite) TestHttpRouterReturnsTheDetectionError() {
	suite.writeRouterFile("this is not Go")
	cli := &ShipwaveCli{RootPath: suite.root}

	_, err := cli.httpRouter()

	suite.Error(err)
	suite.Empty(cli.router)
}
