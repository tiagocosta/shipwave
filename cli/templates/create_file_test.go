package templates

import (
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type createFileTestSuite struct {
	suite.Suite
	root string
}

func TestCreateFileTestSuite(t *testing.T) {
	suite.Run(t, new(createFileTestSuite))
}

func (suite *createFileTestSuite) SetupTest() {
	suite.root = suite.T().TempDir()
}

func (suite *createFileTestSuite) mkdir(rel string) {
	suite.Require().NoError(os.MkdirAll(filepath.Join(suite.root, filepath.FromSlash(rel)), 0o755))
}

func (suite *createFileTestSuite) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(suite.root, filepath.FromSlash(rel)))
	suite.Require().NoError(err)
	return string(b)
}

func (suite *createFileTestSuite) TestCreateFileInFolder() {
	suite.mkdir("internal/framework/http/handlers")

	err := CreateFileFromTemplate(suite.root, "internal/framework/http/handlers", "handler.go.tmpl", "reset_password.go",
		TemplateData{EntityName: "reset_password"})

	suite.Require().NoError(err)
	content := suite.read("internal/framework/http/handlers/reset_password.go")
	suite.Contains(content, "type ResetPasswordHandler struct", "camel must be available to the templates")
	suite.Contains(content, "type resetPasswordRequest struct", "lowerCamel must be available to the templates")
}

func (suite *createFileTestSuite) TestCreateFileAtAnotherPath() {
	suite.mkdir("proto/billing/v1")
	data := TemplateData{EntityName: "Billing", GRPCPackage: "billing"}

	suite.Require().NoError(CreateFileAt(suite.root, "proto/service.proto.tmpl", "proto/billing/v1/billing.proto", data))

	suite.Contains(suite.read("proto/billing/v1/billing.proto"), "service BillingService {")
	suite.ErrorIs(CreateFileAt(suite.root, "proto/service.proto.tmpl", "proto/billing/v1/billing.proto", data), ErrFileExists,
		"an existing file is kept")
}

func (suite *createFileTestSuite) TestCreateFileAtRoot() {
	// an empty folder means the root templates, written at the project root
	err := CreateFileFromTemplate(suite.root, "", "Makefile.tmpl", "Makefile", TemplateData{ProjectName: "shop"})

	suite.Require().NoError(err)
	suite.Contains(suite.read("Makefile"), "BINARY_NAME=shopApp")
}

func (suite *createFileTestSuite) TestCreateFileUsesSnakePlural() {
	suite.mkdir("internal/framework/models")

	err := CreateFileFromTemplate(suite.root, "internal/framework/models", "base_model.go.tmpl", "order_item.go",
		TemplateData{AppName: "github.com/acme/shop", EntityName: "OrderItem"})

	suite.Require().NoError(err)
	suite.Contains(suite.read("internal/framework/models/order_item.go"), `"order_items"`)
}

func (suite *createFileTestSuite) TestCreateFileWithoutData() {
	suite.mkdir("internal/domain")

	suite.Require().NoError(CreateFileFromTemplate(suite.root, "internal/domain", "err_domain.go.tmpl", "err.go", nil))
	suite.Contains(suite.read("internal/domain/err.go"), "package domain")
}

func (suite *createFileTestSuite) TestGoFilesAreFormatted() {
	suite.mkdir("internal/framework/http/handlers")
	suite.mkdir("internal/framework/engine")

	// templates whose indentation mixes tabs, spaces and {{ if }} blocks
	suite.Require().NoError(CreateFileFromTemplate(suite.root, "internal/framework/http/handlers", "welcome.go.tmpl", "welcome.go", nil))
	suite.Require().NoError(CreateFileFromTemplate(suite.root, "internal/framework/engine", "engine.go.tmpl", "engine.go",
		TemplateData{AppName: "github.com/acme/shop", Full: true}))

	for _, rel := range []string{"internal/framework/http/handlers/welcome.go", "internal/framework/engine/engine.go"} {
		content := suite.read(rel)
		formatted, err := format.Source([]byte(content))
		suite.Require().NoError(err, rel)
		suite.Equal(string(formatted), content, "%s must be gofmt-formatted", rel)
	}
}

func (suite *createFileTestSuite) TestInvalidGoIsRejected() {
	// a non-Go template rendered into a .go file
	err := CreateFileFromTemplate(suite.root, "", "env.tmpl", "config.go", TemplateData{AppName: "shop", ProjectName: "shop"})

	suite.Require().Error(err)
	suite.Contains(err.Error(), "the generated code is not valid Go")
	suite.NoFileExists(filepath.Join(suite.root, "config.go"))
}

func (suite *createFileTestSuite) TestNonGoFilesAreNotFormatted() {
	suite.Require().NoError(CreateFileFromTemplate(suite.root, "", "env.tmpl", ".env", TemplateData{AppName: "shop", ProjectName: "shop"}))
	suite.Contains(suite.read(".env"), "\nAPP_NAME=shop\n")
}

func (suite *createFileTestSuite) TestUnknownTemplate() {
	suite.mkdir("internal/domain")

	err := CreateFileFromTemplate(suite.root, "internal/domain", "nope.go.tmpl", "nope.go", nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "failed to create nope.go file")
	suite.NoFileExists(filepath.Join(suite.root, "internal/domain/nope.go"))
}

func (suite *createFileTestSuite) TestTemplateFromAnotherFolder() {
	suite.mkdir("internal/domain")

	// welcome.go.tmpl lives in internal/framework/http/handlers
	suite.Error(CreateFileFromTemplate(suite.root, "internal/domain", "welcome.go.tmpl", "welcome.go", nil))
}

func (suite *createFileTestSuite) TestMissingTargetFolder() {
	err := CreateFileFromTemplate(suite.root, "internal/domain", "err_domain.go.tmpl", "err.go", nil)

	suite.Require().Error(err)
	suite.ErrorIs(err, fs.ErrNotExist)
	suite.Contains(err.Error(), "failed to create err.go file")
}

func (suite *createFileTestSuite) TestExecutionError() {
	suite.mkdir("internal/framework/http/handlers")

	// data without the fields used by the template
	err := CreateFileFromTemplate(suite.root, "internal/framework/http/handlers", "handler.go.tmpl", "login.go",
		struct{ Other string }{})

	suite.Require().Error(err)
	suite.Contains(err.Error(), "can't evaluate field EntityName")
	suite.NoFileExists(filepath.Join(suite.root, "internal/framework/http/handlers/login.go"), "a failing template must leave no partial file")
	suite.Empty(suite.files("internal/framework/http/handlers"))
}

const userCode = "// code written by the user\n"

// existingHandler writes a handler file with user code, as if it had been
// generated and then edited, and returns its relative path.
func (suite *createFileTestSuite) existingHandler() string {
	suite.mkdir("internal/framework/http/handlers")
	rel := "internal/framework/http/handlers/login.go"
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.root, rel), []byte(userCode), 0o644))
	return rel
}

// files lists the names in a folder, temp files included.
func (suite *createFileTestSuite) files(rel string) []string {
	entries, err := os.ReadDir(filepath.Join(suite.root, filepath.FromSlash(rel)))
	suite.Require().NoError(err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (suite *createFileTestSuite) createLogin(opts ...CreateOption) error {
	return CreateFileFromTemplate(suite.root, "internal/framework/http/handlers", "handler.go.tmpl", "login.go",
		TemplateData{EntityName: "login"}, opts...)
}

func (suite *createFileTestSuite) TestRefusesExistingFileByDefault() {
	rel := suite.existingHandler()

	err := suite.createLogin()

	suite.ErrorIs(err, ErrFileExists)
	suite.Contains(err.Error(), "failed to create login.go file")
	suite.Equal(userCode, suite.read(rel), "an existing file must not be replaced")
}

func (suite *createFileTestSuite) TestOverwrite() {
	rel := suite.existingHandler()

	suite.Require().NoError(suite.createLogin(Overwrite()))

	suite.Contains(suite.read(rel), "type LoginHandler struct")
	suite.Equal([]string{"login.go"}, suite.files("internal/framework/http/handlers"), "no temp file must be left behind")
}

func (suite *createFileTestSuite) TestOverwriteKeepsThePermissions() {
	rel := suite.existingHandler()
	path := filepath.Join(suite.root, rel)
	suite.Require().NoError(os.Chmod(path, 0o600))

	suite.Require().NoError(suite.createLogin(Overwrite()))

	info, err := os.Stat(path)
	suite.Require().NoError(err)
	suite.Equal(os.FileMode(0o600), info.Mode().Perm())
}

func (suite *createFileTestSuite) TestOverwriteCreatesMissingFile() {
	suite.mkdir("internal/framework/http/handlers")

	suite.Require().NoError(suite.createLogin(Overwrite()))
	suite.Contains(suite.read("internal/framework/http/handlers/login.go"), "type LoginHandler struct")
}

func (suite *createFileTestSuite) TestOverwriteWithExecutionErrorKeepsTheFile() {
	rel := suite.existingHandler()

	err := CreateFileFromTemplate(suite.root, "internal/framework/http/handlers", "handler.go.tmpl", "login.go",
		struct{ Other string }{}, Overwrite())

	suite.Require().Error(err)
	suite.Equal(userCode, suite.read(rel), "a failing template must not touch the existing file")
	suite.Equal([]string{"login.go"}, suite.files("internal/framework/http/handlers"))
}

func (suite *createFileTestSuite) TestSkipIfExists() {
	rel := suite.existingHandler()

	suite.Require().NoError(suite.createLogin(SkipIfExists()))
	suite.Equal(userCode, suite.read(rel))
}

func (suite *createFileTestSuite) TestSkipIfExistsCreatesMissingFile() {
	suite.mkdir("internal/framework/http/handlers")

	suite.Require().NoError(suite.createLogin(SkipIfExists()))
	suite.Contains(suite.read("internal/framework/http/handlers/login.go"), "type LoginHandler struct")
}

type templateFuncsTestSuite struct {
	suite.Suite
}

func TestTemplateFuncsTestSuite(t *testing.T) {
	suite.Run(t, new(templateFuncsTestSuite))
}

func (suite *templateFuncsTestSuite) TestCamel() {
	for in, want := range map[string]string{
		"car":            "Car",
		"order_item":     "OrderItem",
		"order-item":     "OrderItem",
		"orderItem":      "OrderItem",
		"OrderItem":      "OrderItem",
		"reset password": "ResetPassword",
		"":               "",
	} {
		suite.Equal(want, Camel(in), in)
	}
}

func (suite *templateFuncsTestSuite) TestLowerCamel() {
	for in, want := range map[string]string{
		"car":        "car",
		"Car":        "car",
		"order_item": "orderItem",
		"OrderItem":  "orderItem",
		"":           "",
	} {
		suite.Equal(want, LowerCamel(in), in)
	}
}

func (suite *templateFuncsTestSuite) TestSnakeCasePlural() {
	for in, want := range map[string]string{
		"car":       "cars",
		"Car":       "cars",
		"OrderItem": "order_items",
		"category":  "categories",
		"person":    "people",
		"cars":      "cars",
	} {
		suite.Equal(want, SnakeCasePlural(in), in)
	}
}

// TestEveryTemplateFolderIsEmbedded makes sure each folder CreateFileFromTemplate
// is asked to read from is part of the embedded FS.
func (suite *templateFuncsTestSuite) TestEveryTemplateFolderIsEmbedded() {
	for _, dir := range []string{
		"cmd",
		"root",
		"migrations",
		"internal/domain",
		"internal/usecase",
		"internal/mocks",
		"internal/framework/auth",
		"internal/framework/crypto",
		"internal/framework/database",
		"internal/framework/engine",
		"internal/framework/http/handlers",
		"internal/framework/http/middlewares",
		"internal/framework/http/routes",
		"internal/framework/mail",
		"internal/framework/models",
		"internal/framework/repository/gorm",
		"internal/framework/repository/sql",
	} {
		entries, err := fs.ReadDir(templateFS, dir)

		suite.Require().NoError(err, dir)
		suite.NotEmpty(entries, dir)
		for _, e := range entries {
			if !e.IsDir() {
				suite.True(strings.HasSuffix(e.Name(), ".tmpl") || strings.HasSuffix(e.Name(), ".sql"), "%s/%s", dir, e.Name())
			}
		}
	}
}
