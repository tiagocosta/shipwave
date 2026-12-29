package app

import (
	"os"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
)

func (suite *shipwaveCliTestSuite) TestCreateHttpClient() {
	cli := suite.newProject()
	before := projectFiles(suite.T(), cli.RootPath)

	client, err := cli.CreateHttpClient("billing")

	suite.Require().NoError(err)
	suite.Equal(HttpClient{
		Name:        "billing",
		Prefix:      "HTTP_CLIENT_BILLING_",
		Port:        "internal/domain/billing_client.go",
		Interface:   "BillingClient",
		Adapter:     "internal/framework/clients/billing/client.go",
		AdapterTest: "internal/framework/clients/billing/client_test.go",
		Mock:        "internal/mocks/billing_client.go",
		Field:       "Billing domain.BillingClient",
		Accessor:    "app.Clients.Billing",
		Init: []string{
			`billingHTTP, err := app.httpClient("billing")`,
			"if err != nil {",
			"\treturn err",
			"}",
			"app.Clients.Billing = billing.NewClient(billingHTTP)",
		},
		Imports: []string{
			"github.com/acme/shop/internal/domain",
			"github.com/acme/shop/internal/framework/clients/billing",
		},
		TestConfig: `cfg.HTTPClients = append(cfg.HTTPClients, config.HTTPClient{Name: "billing", Settings: httpclient.Settings{BaseURL: "http://127.0.0.1:1"}})`,
	}, client)
	suite.ElementsMatch(append(before, client.Port, client.Adapter, client.AdapterTest, client.Mock),
		projectFiles(suite.T(), cli.RootPath), "only the client files are created")

	port := readFile(suite.T(), cli.RootPath, client.Port)
	suite.Contains(port, "\ntype BillingClient interface {\n")
	suite.Contains(port, `NewError(ErrNotFound, "BILLING_RESOURCE_NOT_FOUND", "billing resource not found")`)
	adapter := readFile(suite.T(), cli.RootPath, client.Adapter)
	suite.Contains(adapter, "\npackage billing\n")
	suite.Contains(adapter, `"github.com/acme/shop/internal/domain"`)
	suite.Contains(adapter, "HTTP_CLIENT_BILLING_*")
	suite.Contains(readFile(suite.T(), cli.RootPath, client.AdapterTest), `suite.ErrorContains(err, "billing: GET ")`)
	suite.Contains(readFile(suite.T(), cli.RootPath, client.Mock), "type BillingClientMock struct")
	assertGoFilesParse(suite.T(), cli.RootPath)
}

func (suite *shipwaveCliTestSuite) TestCreateHttpClientNames() {
	cli := suite.newProject()

	for name, want := range map[string]HttpClient{
		"PaymentGateway":       {Name: "payment-gateway", Prefix: "HTTP_CLIENT_PAYMENT_GATEWAY_", Adapter: "internal/framework/clients/paymentgateway/client.go", Port: "internal/domain/payment_gateway_client.go"},
		"payment_gateway":      {Name: "payment-gateway", Prefix: "HTTP_CLIENT_PAYMENT_GATEWAY_", Adapter: "internal/framework/clients/paymentgateway/client.go", Port: "internal/domain/payment_gateway_client.go"},
		"payment-gateway":      {Name: "payment-gateway", Prefix: "HTTP_CLIENT_PAYMENT_GATEWAY_", Adapter: "internal/framework/clients/paymentgateway/client.go", Port: "internal/domain/payment_gateway_client.go"},
		"PaymentGatewayClient": {Name: "payment-gateway", Prefix: "HTTP_CLIENT_PAYMENT_GATEWAY_", Adapter: "internal/framework/clients/paymentgateway/client.go", Port: "internal/domain/payment_gateway_client.go"},
		"crm2":                 {Name: "crm-2", Prefix: "HTTP_CLIENT_CRM_2_", Adapter: "internal/framework/clients/crm2/client.go", Port: "internal/domain/crm_2_client.go"},
	} {
		client, err := cli.CreateHttpClient(name)
		suite.Require().NoError(err, name)

		suite.Equal(want.Name, client.Name, name)
		suite.Equal(want.Prefix, client.Prefix, name)
		suite.Equal(want.Adapter, client.Adapter, name)
		suite.Equal(want.Port, client.Port, name)
		for _, file := range []string{client.Port, client.Adapter, client.AdapterTest, client.Mock} {
			suite.Require().NoError(os.Remove(filepath.Join(cli.RootPath, file)))
		}
	}
}

func (suite *shipwaveCliTestSuite) TestCreateHttpClientWithAnInvalidName() {
	cli := suite.newProject()
	before := projectFiles(suite.T(), cli.RootPath)

	for _, name := range []string{"2fa", "client", "_", "-"} {
		_, err := cli.CreateHttpClient(name)

		suite.ErrorIs(err, ErrInvalidClientName, name)
	}
	suite.Equal(before, projectFiles(suite.T(), cli.RootPath), "nothing is created")
}

func (suite *shipwaveCliTestSuite) TestCreateHttpClientOutsideAProject() {
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	_, err := cli.CreateHttpClient("billing")

	suite.ErrorIs(err, ErrConfigNotLoaded)
}

// A client is created whole or not at all: when one of its files exists,
// none is created and the existing one is kept.
func (suite *shipwaveCliTestSuite) TestCreateHttpClientKeepsTheExistingFiles() {
	cli := suite.newProject()
	mock := filepath.Join(cli.RootPath, "internal/mocks/billing_client.go")
	suite.Require().NoError(os.MkdirAll(filepath.Dir(mock), 0o755))
	suite.Require().NoError(os.WriteFile(mock, []byte("// user code\n"), 0o644))

	_, err := cli.CreateHttpClient("billing")

	suite.ErrorIs(err, templates.ErrFileExists)
	suite.ErrorContains(err, "internal/mocks/billing_client.go")
	suite.Equal("// user code\n", readFile(suite.T(), cli.RootPath, "internal/mocks/billing_client.go"))
	suite.NoFileExists(filepath.Join(cli.RootPath, "internal/domain/billing_client.go"))
	suite.NoDirExists(filepath.Join(cli.RootPath, "internal/framework/clients/billing"))

	suite.Require().NoError(os.Remove(mock))
	_, err = cli.CreateHttpClient("billing")
	suite.Require().NoError(err)
	_, err = cli.CreateHttpClient("billing")
	suite.ErrorIs(err, templates.ErrFileExists, "twice")
}

// The engine of a project with the auth already imports the domain: only
// the adapter's import is printed.
func (suite *shipwaveCliTestSuite) TestCreateHttpClientWithAuth() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")
	cli := suite.newProject()
	suite.Require().ErrorIs(cli.WithAuth(), ErrAuthMigrations)

	client, err := cli.CreateHttpClient("billing")

	suite.Require().NoError(err)
	suite.Equal([]string{"github.com/acme/shop/internal/framework/clients/billing"}, client.Imports)
	assertGoFilesParse(suite.T(), cli.RootPath)
}
