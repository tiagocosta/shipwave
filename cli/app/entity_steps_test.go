package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type entityStepsTestSuite struct {
	suite.Suite
}

func TestEntityStepsTestSuite(t *testing.T) {
	suite.Run(t, new(entityStepsTestSuite))
}

// project is a CLI on a project with router, and the auth when auth is set.
func (suite *entityStepsTestSuite) project(router string, auth bool) *ShipwaveCli {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")
	cli.router = router
	if auth {
		path := filepath.Join(cli.RootPath, authContextFile)
		suite.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
		suite.Require().NoError(os.WriteFile(path, []byte("package auth\n"), 0o644))
	}
	return cli
}

func (suite *entityStepsTestSuite) Test_GivenACompoundName_WhenEntitySteps_ThenTheNamesOfTheEntity() {
	steps, err := suite.project("std", true).EntitySteps("order_items")
	suite.Require().NoError(err)

	suite.Equal("shipwave make migration create_order_items_table", steps.Migration)
	suite.Equal([]string{
		"orderItems := gormrepo.NewOrderItemRepository(gormdb.NewGormDB(app.DB.DBType, app.DB.Pool))",
		"app.Handlers.OrderItem = handlers.NewOrderItemHandler(handlers.OrderItemUsecases{",
		"\tCreate: usecase.NewCreateOrderItemUsecase(orderItems),",
		"\tGet:    usecase.NewGetOrderItemByIDUsecase(orderItems),",
		"\tList:   usecase.NewListOrderItemUsecase(orderItems),",
		"\tUpdate: usecase.NewUpdateOrderItemUsecase(orderItems),",
		"\tDelete: usecase.NewDeleteOrderItemUsecase(orderItems),",
		"})",
	}, steps.Wire)
	suite.Equal([]string{
		`gormdb "github.com/acme/shop/internal/framework/database"`,
		`gormrepo "github.com/acme/shop/internal/framework/repository/gorm"`,
		`"github.com/acme/shop/internal/usecase"`,
	}, steps.Imports)
	suite.Equal("OrderItem *handlers.OrderItemHandler", steps.Field)
}

func (suite *entityStepsTestSuite) Test_GivenEachRouter_WhenEntitySteps_ThenTheRoutesInItsSyntax() {
	cases := map[string][]string{
		"std": {
			`protected.GET("/cars", handlers.Car.List)`,
			`protected.POST("/cars", handlers.Car.Create)`,
			`protected.GET("/cars/{id}", handlers.Car.Get)`,
			`protected.PUT("/cars/{id}", handlers.Car.Update)`,
			`protected.DELETE("/cars/{id}", handlers.Car.Delete)`,
		},
		"chi": {
			`protected.Get("/cars", handlers.Car.List)`,
			`protected.Post("/cars", handlers.Car.Create)`,
			`protected.Get("/cars/{id}", handlers.Car.Get)`,
			`protected.Put("/cars/{id}", handlers.Car.Update)`,
			`protected.Delete("/cars/{id}", handlers.Car.Delete)`,
		},
		"gin": {
			`protected.GET("/cars", std(handlers.Car.List))`,
			`protected.POST("/cars", std(handlers.Car.Create))`,
			`protected.GET("/cars/:id", std(handlers.Car.Get))`,
			`protected.PUT("/cars/:id", std(handlers.Car.Update))`,
			`protected.DELETE("/cars/:id", std(handlers.Car.Delete))`,
		},
	}
	for router, routes := range cases {
		steps, err := suite.project(router, true).EntitySteps("car")
		suite.Require().NoError(err, router)
		suite.Equal(routes, steps.Routes, router)
	}
}

func (suite *entityStepsTestSuite) Test_GivenTheAuth_WhenEntitySteps_ThenProtectedAndPinnedInTheRoutesTest() {
	steps, err := suite.project("std", true).EntitySteps("car")
	suite.Require().NoError(err)

	suite.True(steps.Protected)
	suite.Equal([]string{
		`"GET " + APIBasePath + "/cars",`,
		`"POST " + APIBasePath + "/cars",`,
		`"GET " + APIBasePath + "/cars/" + idParam,`,
		`"PUT " + APIBasePath + "/cars/" + idParam,`,
		`"DELETE " + APIBasePath + "/cars/" + idParam,`,
	}, steps.RoutesTest)
	suite.Equal(`APIBasePath + "/cars",`, steps.Prefix)
	suite.Equal("cars := gormrepo.NewCarRepository(gormdb.NewGormDB(app.DB.DBType, app.DB.Pool))", steps.Wire[0],
		"the auth always has the database")
}

func (suite *entityStepsTestSuite) Test_GivenNoAuth_WhenEntitySteps_ThenPublicAndWiredOnlyWithTheDatabase() {
	for router, group := range map[string]string{"std": "public", "chi": "v1", "gin": "public"} {
		steps, err := suite.project(router, false).EntitySteps("car")
		suite.Require().NoError(err, router)

		suite.False(steps.Protected, router)
		suite.Empty(steps.RoutesTest, router)
		suite.Empty(steps.Prefix, router)
		suite.Regexp(`^`+group+`\.`, steps.Routes[0], router)
		suite.Equal("if app.DB != nil { // the cars need the database", steps.Wire[0], router)
		suite.Equal("\tcars := gormrepo.NewCarRepository(gormdb.NewGormDB(app.DB.DBType, app.DB.Pool))", steps.Wire[1], router)
		suite.Equal("}", steps.Wire[len(steps.Wire)-1], router)
	}
}

// With tracing, the GORM of the repository traces its queries: it gets the
// app's provider.
func (suite *entityStepsTestSuite) Test_GivenTracing_WhenEntitySteps_ThenTheDatabaseGetsTheProvider() {
	for _, auth := range []bool{true, false} {
		cli := suite.project("std", auth)
		path := filepath.Join(cli.RootPath, tracingFile)
		suite.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
		suite.Require().NoError(os.WriteFile(path, []byte("package engine\n"), 0o644))

		steps, err := cli.EntitySteps("car")
		suite.Require().NoError(err)

		indent := "\t" // without the auth, the wiring is inside "if app.DB != nil"
		if auth {
			indent = ""
		}
		suite.Contains(steps.Wire, indent+"cars := gormrepo.NewCarRepository(gormdb.NewGormDB(app.DB.DBType, app.DB.Pool, app.Tracing))", "auth=%v", auth)
	}
}
