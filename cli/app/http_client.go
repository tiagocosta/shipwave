package app

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/iancoleman/strcase"
	"github.com/tiagocosta/shipwave/cli/templates"
)

// ErrInvalidClientName is returned for an HTTP client name that does not
// start with a letter.
var ErrInvalidClientName = errors.New("invalid HTTP client name: use letters and digits, starting with a letter, such as billing or PaymentGateway")

// engineFile is the engine, where the clients are created.
const engineFile = "internal/framework/engine/engine.go"

// HttpClient is the client of an HTTP service created by CreateHttpClient.
type HttpClient struct {
	// Name is the name of the service in HTTP_CLIENT_SERVICES, such as
	// payment-gateway; Prefix the start of its variables, such as
	// HTTP_CLIENT_PAYMENT_GATEWAY_.
	Name   string
	Prefix string
	// Port is the port of the domain, such as
	// internal/domain/payment_gateway_client.go, and Interface its type, such
	// as PaymentGatewayClient.
	Port      string
	Interface string
	// Adapter and AdapterTest are the adapter that calls the service and its
	// test, in internal/framework/clients/<package>.
	Adapter     string
	AdapterTest string
	// Mock is the mock of the port, for the tests of the usecases.
	Mock string
	// Field is the field of the engine's Clients that holds the client, and
	// Accessor how the engine reads it, such as app.Clients.PaymentGateway.
	Field    string
	Accessor string
	// Init are the lines of initHttpClients that create the client.
	Init []string
	// Imports are the packages the engine needs for Field and Init, and does
	// not import yet.
	Imports []string
	// TestConfig is the line of testConfig, in the engine's test, that
	// configures the service: New makes its client.
	TestConfig string
}

// CreateHttpClient creates the client of an HTTP service the app calls: the
// port of the domain, with an example call, its adapter in
// internal/framework/clients, on pkg/httpclient, with a test, and its mock.
// A compound name gives one package: PaymentGateway, payment_gateway and
// payment-gateway create the payment-gateway service, in the paymentgateway
// package; a trailing "Client" word is dropped. The client is created and
// configured by hand in the engine and .env: nothing existing is changed.
func (cli *ShipwaveCli) CreateHttpClient(name string) (HttpClient, error) {
	if err := cli.ensureConfig(); err != nil {
		return HttpClient{}, err
	}

	snake := strings.TrimSuffix(strcase.ToSnake(name), "_client")
	if snake == "client" {
		snake = ""
	}
	pkg := strings.ReplaceAll(snake, "_", "")
	if !grpcPackagePattern.MatchString(pkg) {
		return HttpClient{}, fmt.Errorf("%w: %q", ErrInvalidClientName, name)
	}
	camel := strcase.ToCamel(snake)
	kebab := strings.ReplaceAll(snake, "_", "-")
	code := strings.ToUpper(snake)
	dir := path.Join("internal/framework/clients", pkg)

	client := HttpClient{
		Name:        kebab,
		Prefix:      "HTTP_CLIENT_" + code + "_",
		Port:        path.Join("internal/domain", snake+"_client.go"),
		Interface:   camel + "Client",
		Adapter:     path.Join(dir, "client.go"),
		AdapterTest: path.Join(dir, "client_test.go"),
		Mock:        path.Join("internal/mocks", snake+"_client.go"),
		Field:       fmt.Sprintf("%s domain.%sClient", camel, camel),
		Accessor:    "app.Clients." + camel,
		TestConfig:  fmt.Sprintf(`cfg.HTTPClients = append(cfg.HTTPClients, config.HTTPClient{Name: %q, Settings: httpclient.Settings{BaseURL: "http://127.0.0.1:1"}})`, kebab),
		Init: []string{
			fmt.Sprintf("%sHTTP, err := app.httpClient(%q)", strcase.ToLowerCamel(snake), kebab),
			"if err != nil {",
			"\treturn err",
			"}",
			fmt.Sprintf("app.Clients.%s = %s.NewClient(%sHTTP)", camel, pkg, strcase.ToLowerCamel(snake)),
		},
	}
	engine, err := os.ReadFile(filepath.Join(cli.RootPath, filepath.FromSlash(engineFile)))
	if err != nil {
		return HttpClient{}, err
	}
	for _, imp := range []string{cli.GetAppName() + "/internal/domain", cli.GetAppName() + "/" + dir} {
		if !strings.Contains(string(engine), fmt.Sprintf("%q", imp)) {
			client.Imports = append(client.Imports, imp)
		}
	}

	files := map[string]string{
		"internal/domain/http_client.go.tmpl":            client.Port,
		"internal/framework/clients/client.go.tmpl":      client.Adapter,
		"internal/framework/clients/client_test.go.tmpl": client.AdapterTest,
		"internal/mocks/http_client.go.tmpl":             client.Mock,
	}
	// a client is created whole or not at all
	for _, file := range files {
		if _, err := os.Stat(filepath.Join(cli.RootPath, filepath.FromSlash(file))); err == nil {
			return HttpClient{}, fmt.Errorf("%w: %s", templates.ErrFileExists, file)
		}
	}

	data := templates.TemplateData{
		AppName:       cli.GetAppName(),
		EntityName:    camel,
		ClientName:    kebab,
		ClientPackage: pkg,
		ClientCode:    code,
	}
	for template, file := range files {
		if err := os.MkdirAll(filepath.Join(cli.RootPath, filepath.FromSlash(path.Dir(file))), 0o755); err != nil {
			return HttpClient{}, err
		}
		if err := templates.CreateFileAt(cli.RootPath, template, file, data); err != nil {
			return HttpClient{}, err
		}
	}

	return client, nil
}
