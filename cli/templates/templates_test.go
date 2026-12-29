package templates

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type templatesTestSuite struct {
	suite.Suite
	root string
	data TemplateData
}

func TestTemplatesTestSuite(t *testing.T) {
	suite.Run(t, new(templatesTestSuite))
}

// SetupTest creates an empty project root and the data used to render the templates.
func (suite *templatesTestSuite) SetupTest() {
	suite.root = suite.T().TempDir()
	suite.data = TemplateData{
		AppName:       "github.com/example/myapp",
		EntityName:    "car",
		Full:          true,
		GRPCPackage:   "car",
		ClientName:    "car",
		ClientPackage: "car",
		ClientCode:    "CAR",
		Event:         "users.activated",
	}
}

// render renders the embedded template at tmplPath into the project root and returns its content.
func (suite *templatesTestSuite) render(tmplPath string) string {
	dir, name := path.Split(tmplPath)
	dir = strings.TrimSuffix(dir, "/")
	fileName := strings.TrimSuffix(name, ".tmpl")

	folder := dir
	if dir == "root" {
		folder = ""
	}
	suite.Require().NoError(os.MkdirAll(filepath.Join(suite.root, folder), 0o755))
	suite.Require().NoError(CreateFileFromTemplate(suite.root, folder, name, fileName, suite.data), tmplPath)

	content, err := os.ReadFile(filepath.Join(suite.root, folder, fileName))
	suite.Require().NoError(err)
	return string(content)
}

// embeddedTemplates lists every file embedded in templateFS.
func (suite *templatesTestSuite) embeddedTemplates() []string {
	var paths []string
	err := fs.WalkDir(templateFS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			paths = append(paths, p)
		}
		return nil
	})
	suite.Require().NoError(err)
	suite.Require().NotEmpty(paths)
	return paths
}

// variants renders the templates of each kind of project: basic and with
// auth (Full), each without and with gRPC, and without and with messaging,
// on each database.
func (suite *templatesTestSuite) variants(render func()) {
	for _, database := range []string{"postgres", "mysql", "mariadb"} {
		for _, full := range []bool{false, true} {
			for _, grpc := range []bool{false, true} {
				for _, messaging := range []bool{false, true} {
					suite.data.Database, suite.data.Full, suite.data.GRPC, suite.data.Messaging = database, full, grpc, messaging
					suite.root = suite.T().TempDir()
					render()
				}
			}
		}
	}
}

func (suite *templatesTestSuite) TestAllTemplatesRenderWithoutMissingValues() {
	suite.variants(func() {
		for _, p := range suite.embeddedTemplates() {
			content := suite.render(p)

			suite.NotContains(content, "<no value>", "%s renders a missing value (%+v)", p, suite.data)
		}
	})
}

func (suite *templatesTestSuite) TestGoTemplatesRenderValidGo() {
	suite.variants(func() {
		for _, p := range suite.embeddedTemplates() {
			if !strings.HasSuffix(p, ".go.tmpl") {
				continue
			}
			content := suite.render(p)

			_, err := parser.ParseFile(token.NewFileSet(), p, content, parser.AllErrors)
			suite.NoError(err, "%s must render valid Go (%+v)", p, suite.data)
		}
	})
}

func (suite *templatesTestSuite) TestEmailTemplatesKeepPlaceholders() {
	content := suite.render("internal/framework/mail/email_templates.go.tmpl")

	// The generated code renders these at runtime with html/template,
	// so the CLI must output them literally.
	suite.Equal(2, strings.Count(content, "{{.FirstName}}"))
	suite.Equal(3, strings.Count(content, "{{.Link}}"))
	suite.Equal(2, strings.Count(content, "{{.ExpiresIn}}"))
	suite.NotContains(content, "24 hours", "the expiration comes from the token TTL")
	suite.NotContains(content, "30 minutes", "the expiration comes from the token TTL")
	suite.Contains(content, "Activate Account")
	suite.Contains(content, "Reset Password")
}

func (suite *templatesTestSuite) TestEmailSubjects() {
	content := suite.render("internal/framework/mail/smtp_mailer.go.tmpl")

	suite.Contains(content, `"Activate your account"`)
	suite.Contains(content, `"Reset your password"`)
}

func (suite *templatesTestSuite) TestEmailExpirationComesFromTokenTTL() {
	content := suite.render("internal/framework/mail/smtp_mailer.go.tmpl")

	suite.Contains(content, `"ExpiresIn": mailer.HumanizeDuration(m.activationTTL)`)
	suite.Contains(content, `"ExpiresIn": mailer.HumanizeDuration(m.resetTTL)`)

	// the engine gives the TTLs in the order of the parameters
	suite.Contains(content, "func NewSMTPMailer(smtp *mailer.SMTPMailer, frontendURL string, activationTTL, resetTTL time.Duration)")
	suite.Contains(suite.render("internal/framework/engine/engine.go.tmpl"),
		"app.Config.Token.ActivationTTL, app.Config.Token.ForgotPasswordTTL)")
}

func (suite *templatesTestSuite) TestResendActivationUsesActivationTTL() {
	content := suite.render("internal/framework/engine/engine.go.tmpl")

	suite.Contains(content, "usecase.NewResendActivationUserUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.TokenGenerator, token.ActivationTTL, app.emails, emailAttempts)")
}

func (suite *templatesTestSuite) TestGrpcServiceProto() {
	suite.data.EntityName, suite.data.GRPCPackage = "OrderItem", "orderitem"

	content := suite.render("proto/service.proto.tmpl")

	suite.Contains(content, "\npackage orderitem.v1;\n")
	suite.Contains(content, "\nservice OrderItemService {\n")
	suite.Contains(content, "rpc GetOrderItem(GetOrderItemRequest) returns (GetOrderItemResponse);")
	suite.Contains(content, "internal/framework/grpc/orderitemv1")
	suite.NotContains(content, "go_package", "make proto chooses the Go package")
}
