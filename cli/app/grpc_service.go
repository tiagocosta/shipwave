package app

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iancoleman/strcase"
	"github.com/tiagocosta/shipwave/cli/templates"
)

var (
	// ErrNoGRPC is returned by the gRPC generators in a project created
	// without --with-grpc.
	ErrNoGRPC = errors.New("the project does not use gRPC: create it with 'shipwave new --with-grpc', or add gRPC by hand (see 'Adding gRPC to an existing project' in the shipwave guide)")
	// ErrInvalidServiceName is returned for a gRPC service name that does not
	// start with a letter.
	ErrInvalidServiceName = errors.New("invalid gRPC service name: use letters and digits, starting with a letter, such as billing or OrderItem")
)

// authContextFile is the authentication in the context, in a project with
// the auth.
const authContextFile = "internal/framework/auth/context.go"

var grpcPackagePattern = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// GrpcService is a gRPC service created by CreateGrpcService.
type GrpcService struct {
	// Name is the name of the service in the .proto, such as OrderItemService.
	Name string
	// Proto is the contract, such as proto/orderitem/v1/orderitem.proto.
	Proto string
	// Server and ServerTest are the server of the service and its test.
	Server     string
	ServerTest string
	// Imports are the packages the engine needs to register the service.
	Imports []string
	// Register are the lines that register the service in the engine's
	// registerGrpcServices, with its auth rule in a project with the auth.
	Register []string
}

// CreateGrpcService creates a gRPC service: its contract in proto/, with an
// example method, and its server in internal/framework/grpc/servers, with a
// test. A compound name gives one package: OrderItem, order_item and
// order-item create the orderitem.v1.OrderItemService service; a trailing
// "Service" word is dropped (BillingService creates billing.v1.BillingService). The Go code of the contract is made by "make proto",
// and the service is registered by hand in the engine: nothing existing is
// changed.
func (cli *ShipwaveCli) CreateGrpcService(name string) (GrpcService, error) {
	if err := cli.ensureConfig(); err != nil {
		return GrpcService{}, err
	}
	if !cli.usesGRPC() {
		return GrpcService{}, ErrNoGRPC
	}

	// the trailing "Service" word is dropped: nothing is left of "service"
	snake := strings.TrimSuffix(strcase.ToSnake(name), "_service")
	if snake == "service" {
		snake = ""
	}
	pkg := strings.ReplaceAll(snake, "_", "")
	if !grpcPackagePattern.MatchString(pkg) {
		return GrpcService{}, fmt.Errorf("%w: %q", ErrInvalidServiceName, name)
	}
	camel := strcase.ToCamel(snake)
	goPkg := pkg + "v1"

	service := GrpcService{
		Name:       camel + "Service",
		Proto:      path.Join("proto", pkg, "v1", pkg+".proto"),
		Server:     path.Join("internal/framework/grpc/servers", snake+".go"),
		ServerTest: path.Join("internal/framework/grpc/servers", snake+"_test.go"),
		Imports: []string{
			cli.GetAppName() + "/internal/framework/grpc/" + goPkg,
			cli.GetAppName() + "/internal/framework/grpc/servers",
		},
		Register: []string{
			fmt.Sprintf("%s.Register%sServiceServer(app.GRPC.Server, servers.New%sServer())", goPkg, camel, camel),
		},
	}
	full := cli.usesAuth()
	if full {
		service.Imports = append(service.Imports, "github.com/tiagocosta/shipwave/pkg/grpcauth")
		service.Register = append(service.Register,
			fmt.Sprintf("app.GRPC.Auth.Service(%s.%sService_ServiceDesc.ServiceName, grpcauth.Required)", goPkg, camel))
	}

	// a service is created whole or not at all
	for _, file := range []string{service.Proto, service.Server, service.ServerTest} {
		if _, err := os.Stat(filepath.Join(cli.RootPath, filepath.FromSlash(file))); err == nil {
			return GrpcService{}, fmt.Errorf("%w: %s", templates.ErrFileExists, file)
		}
	}

	data := templates.TemplateData{
		AppName:     cli.GetAppName(),
		EntityName:  camel,
		GRPCPackage: pkg,
		Full:        full,
	}
	for _, file := range []string{service.Proto, service.Server} {
		if err := os.MkdirAll(filepath.Join(cli.RootPath, filepath.FromSlash(path.Dir(file))), 0o755); err != nil {
			return GrpcService{}, err
		}
	}
	if err := templates.CreateFileAt(cli.RootPath, "proto/service.proto.tmpl", service.Proto, data); err != nil {
		return GrpcService{}, err
	}
	for template, file := range map[string]string{
		"internal/framework/grpc/servers/service.go.tmpl":      service.Server,
		"internal/framework/grpc/servers/service_test.go.tmpl": service.ServerTest,
	} {
		if err := templates.CreateFileAt(cli.RootPath, template, file, data); err != nil {
			return GrpcService{}, err
		}
	}

	return service, nil
}

// usesAuth tells whether the project has the auth (shipwave new --with-auth).
func (cli *ShipwaveCli) usesAuth() bool {
	_, err := os.Stat(filepath.Join(cli.RootPath, authContextFile))
	return err == nil
}
