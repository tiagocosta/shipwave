package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
	"github.com/tiagocosta/shipwave/pkg/database"
)

func (cli *ShipwaveCli) createAuthMigrations() error {
	return cli.createMigrationFiles("auth_tables", "auth_tables", nil)
}

func (cli *ShipwaveCli) createAuthDomainFiles() error {
	if err := cli.createUserDomainFiles(); err != nil {
		return err
	}

	if err := cli.createPaginationDomainFiles(); err != nil {
		return err
	}

	if err := cli.createPasswordHahserDomainFiles(); err != nil {
		return err
	}

	if err := cli.createCacheDomainFiles(); err != nil {
		return err
	}

	if err := cli.createMailerDomainFiles(); err != nil {
		return err
	}

	if err := cli.createTokenDomainFiles(); err != nil {
		return err
	}

	// the audit trail of the admins and the events of the accounts, which the
	// usecases publish with or without messaging
	data := templates.TemplateData{AppName: cli.GetAppName()}
	if err := cli.createFilesIn("internal/domain", data, nil, "admin_action.go", "account_events.go"); err != nil {
		return err
	}
	if err := cli.createFilesIn("internal/domain", data, []templates.CreateOption{templates.SkipIfExists()}, "event.go"); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createUserDomainFiles() error {
	templateFolderPath := "internal/domain"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "user.go.tmpl", "user.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "user_test.go.tmpl", "user_test.go", data); err != nil {
		return err
	}

	if err := cli.createFilesIn(templateFolderPath, data, nil, "role.go", "role_test.go", "user_block_test.go"); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createPaginationDomainFiles() error {
	templateFolderPath := "internal/domain"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "pagination.go.tmpl", "pagination.go", nil, templates.SkipIfExists()); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createPasswordHahserDomainFiles() error {
	templateFolderPath := "internal/domain"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "password_hasher.go.tmpl", "password_hasher.go", nil); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createCacheDomainFiles() error {
	templateFolderPath := "internal/domain"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "cache.go.tmpl", "cache.go", nil); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createMailerDomainFiles() error {
	templateFolderPath := "internal/domain"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "mailer.go.tmpl", "mailer.go", nil); err != nil {
		return err
	}

	// the limit of the attempts of an account (logins, e-mails sent)
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "attempt_limiter.go.tmpl", "attempt_limiter.go", nil); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createTokenDomainFiles() error {
	templateFolderPath := "internal/domain"

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token_generator.go.tmpl", "token_generator.go", nil); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token.go.tmpl", "token.go", nil); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token_test.go.tmpl", "token_test.go", nil); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createAuthFrameworkFiles() error {
	if err := cli.createAuthTokenFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createCryptoFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createDatabaseFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createHttpHandlerResponseFile(); err != nil {
		return err
	}

	if err := cli.createHttpHandlersAuthFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createHttpAuthMiddlewareFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createHttpRoutesFile(true); err != nil {
		return err
	}

	if err := cli.createConfigFiles(true); err != nil {
		return err
	}

	if err := cli.createEngineFile(true); err != nil {
		return err
	}

	if err := cli.createTracingFiles(true); err != nil {
		return err
	}

	if err := cli.createMetricsFiles(true); err != nil {
		return err
	}

	if err := cli.createGrpcServerFiles(true); err != nil {
		return err
	}

	if err := cli.createGrpcAuthFiles(); err != nil {
		return err
	}

	if err := cli.createMailerFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createModelsFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createGormRepositoriesFrameworkFiles(); err != nil {
		return err
	}

	if err := cli.createSqlRepositoriesFrameworkFiles(); err != nil {
		return err
	}

	// with messaging, the messages of the account events
	if cli.usesMessaging() {
		data := templates.TemplateData{AppName: cli.GetAppName(), Full: true, Messaging: true}
		// replaces the ones without them, created with the messaging
		if err := cli.createFilesIn("internal/framework/messaging", data, []templates.CreateOption{templates.Overwrite()}, "messages.go", "messages_test.go"); err != nil {
			return err
		}
	}

	// the commands of the app (cmd/main.go with arguments), such as roles
	commandsFolder := "internal/framework/commands"
	if err := os.MkdirAll(filepath.Join(cli.RootPath, filepath.FromSlash(commandsFolder)), 0o755); err != nil {
		return err
	}
	data := templates.TemplateData{AppName: cli.GetAppName()}
	if err := cli.createFilesIn(commandsFolder, data, nil, "commands.go", "commands_test.go"); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createAuthTokenFrameworkFiles() error {
	templateFolderPath := "internal/framework/auth"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "opaque_token_manager.go.tmpl", "opaque_token_manager.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "opaque_token_manager_test.go.tmpl", "opaque_token_manager_test.go", data); err != nil {
		return err
	}

	if err := cli.createFilesIn(templateFolderPath, data, nil, "token_cleanup.go", "token_cleanup_test.go"); err != nil {
		return err
	}

	if err := cli.createFilesIn(templateFolderPath, data, nil, "attempt_limiter.go", "attempt_limiter_test.go"); err != nil {
		return err
	}

	// the authentication in the context, shared by HTTP and gRPC
	if err := cli.createFilesIn(templateFolderPath, data, nil, "context.go", "context_test.go"); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createCryptoFrameworkFiles() error {
	templateFolderPath := "internal/framework/crypto"
	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "bcrypt.go.tmpl", "bcrypt.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "bcrypt_test.go.tmpl", "bcrypt_test.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token_generator.go.tmpl", "token_generator.go", nil); err != nil {
		return err
	}

	return nil
}

// createDatabaseFrameworkFiles creates the GORM database on the pool, with
// its logger, and its test. The auth, the messaging and make entity create
// them, so they are skipped when they already exist.
func (cli *ShipwaveCli) createDatabaseFrameworkFiles() error {
	folder := "internal/framework/database"
	if err := os.MkdirAll(filepath.Join(cli.RootPath, filepath.FromSlash(folder)), 0o755); err != nil {
		return err
	}
	data := templates.TemplateData{Tracing: cli.usesTracing()}
	return cli.createFilesIn(folder, data, []templates.CreateOption{templates.SkipIfExists()}, "db.go", "db_test.go")
}

func (cli *ShipwaveCli) createHttpHandlerResponseFile() error {
	templateFolderPath := "internal/framework/http/handlers"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "response.go.tmpl", "response.go", data, templates.SkipIfExists()); err != nil {
		return err
	}
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "response_test.go.tmpl", "response_test.go", data, templates.SkipIfExists()); err != nil {
		return err
	}

	// decodeJSON, the reading and validation of the request bodies
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "request.go.tmpl", "request.go", data, templates.SkipIfExists()); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createHttpHandlersHealthCheckFrameworkFiles() error {
	templateFolderPath := "internal/framework/http/handlers"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "health_check.go.tmpl", "health_check.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "health_check_test.go.tmpl", "health_check_test.go", data); err != nil {
		return err
	}

	return nil
}

// createHttpHandlersAuthFrameworkFiles renders the handlers of the auth, one
// per area (auth, registration, account, sessions, admin), and the tests of
// the rules they share: the errors, the bodies, the authentication and the
// refresh token cookie.
func (cli *ShipwaveCli) createHttpHandlersAuthFrameworkFiles() error {
	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	// a listing of make entity may have rendered it already
	if err := cli.createFilesIn("internal/framework/http/handlers", data, []templates.CreateOption{templates.SkipIfExists()}, "pagination.go"); err != nil {
		return err
	}

	return cli.createFilesIn("internal/framework/http/handlers", data, nil,
		"auth.go", "registration.go",
		"account.go", "account_test.go",
		"sessions.go",
		"admin_users.go", "admin_users_test.go", "admin_actions.go",
		"auth_refresh_cookie_test.go", "request_validation_test.go", "request_test.go",
		"authentication_required_test.go", "error_responses_test.go")
}

func (cli *ShipwaveCli) createHttpAuthMiddlewareFrameworkFiles() error {
	templateFolderPath := "internal/framework/http/middlewares"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "auth_middleware.go.tmpl", "auth_middleware.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "auth_middleware_test.go.tmpl", "auth_middleware_test.go", data); err != nil {
		return err
	}

	for _, name := range []string{"rate_limit_middleware.go", "rate_limit_middleware_test.go"} {
		if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, name+".tmpl", name, data); err != nil {
			return err
		}
	}

	return nil
}

// createGrpcAuthFiles creates the authenticator of the gRPC calls when the
// project uses gRPC.
func (cli *ShipwaveCli) createGrpcAuthFiles() error {
	if !cli.usesGRPC() {
		return nil
	}

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}
	return cli.createFilesIn("internal/framework/grpc/interceptors", data, nil, "authenticator.go", "authenticator_test.go")
}

func (cli *ShipwaveCli) createMailerFrameworkFiles() error {
	templateFolderPath := "internal/framework/mail"

	if err := cli.createFilesIn(templateFolderPath, templates.TemplateData{}, nil, "console_mailer.go", "console_mailer_test.go"); err != nil {
		return err
	}

	// sends the emails in the background, after the request answers
	data := templates.TemplateData{AppName: cli.GetAppName()}
	if err := cli.createFilesIn(templateFolderPath, data, nil, "async_mailer.go", "async_mailer_test.go"); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "smtp_mailer.go.tmpl", "smtp_mailer.go", nil); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "email_templates.go.tmpl", "email_templates.go", nil); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createModelsFrameworkFiles() error {
	templateFolderPath := "internal/framework/models"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token.go.tmpl", "token.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "user.go.tmpl", "user.go", data); err != nil {
		return err
	}

	if err := cli.createFilesIn(templateFolderPath, data, nil, "admin_action.go"); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createGormRepositoriesFrameworkFiles() error {
	templateFolderPath := "internal/framework/repository/gorm"

	data := templates.TemplateData{
		AppName:  cli.GetAppName(),
		Database: cli.GetDBType(),
		Tracing:  cli.usesTracing(),
	}

	switch data.Database {
	case database.Postgres, database.Mysql, database.MariaDB:
	default:
		return fmt.Errorf("%w (got %q)", ErrUnsupportedDatabase, data.Database)
	}

	if err := cli.createTransactorFiles(); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token_repository.go.tmpl", "token_repository.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "user_repository.go.tmpl", "user_repository.go", data); err != nil {
		return err
	}

	if err := cli.createFilesIn(templateFolderPath, data, nil, "admin_action_repository.go"); err != nil {
		return err
	}

	// the repositories are tested on a real database, the one of the project;
	// admin_race_test.go runs two admin usecases on it at the same time.
	// database_test.go starts it, and messaging creates it too.
	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "database_test.go.tmpl", "database_test.go", data,
		templates.SkipIfExists()); err != nil {
		return err
	}
	for _, name := range []string{"transactor_test.go", "token_repository_test.go", "user_repository_test.go",
		"admin_action_repository_test.go", "admin_race_test.go"} {
		if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, name+".tmpl", name, data); err != nil {
			return err
		}
	}

	return nil
}

func (cli *ShipwaveCli) createSqlRepositoriesFrameworkFiles() error {
	templateFolderPath := "internal/framework/repository/sql"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "user_repository.go.tmpl", "user_repository.go", data); err != nil {
		return err
	}

	return nil
}

// createAuthUsecaseFiles renders the usecases of the auth, one file per area
// with its tests: auth (login, refresh, logout, password reset), registration
// (sign-up, activation), account (/users/me), sessions, users (the reads and
// the roles) and the admin routes.
func (cli *ShipwaveCli) createAuthUsecaseFiles() error {
	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	// a listing of make entity may have rendered it already
	if err := cli.createFilesIn("internal/usecase", data, []templates.CreateOption{templates.SkipIfExists()}, "pagination.go"); err != nil {
		return err
	}

	return cli.createFilesIn("internal/usecase", data, nil,
		"auth.go", "auth_test.go",
		"registration.go", "registration_test.go",
		"account.go", "account_test.go",
		"sessions.go", "sessions_test.go",
		"users.go", "users_test.go",
		"email_lookup_test.go",
		"admin_users.go", "admin_users_test.go")
}

func (cli *ShipwaveCli) createAuthMocksFiles() error {

	if err := cli.createPasswordHahserMockFiles(); err != nil {
		return err
	}

	if err := cli.createMailerMockFiles(); err != nil {
		return err
	}

	if err := cli.createCacheMockFiles(); err != nil {
		return err
	}

	if err := cli.createTransactorMockFiles(); err != nil {
		return err
	}

	if err := cli.createTokenMockFiles(); err != nil {
		return err
	}

	if err := cli.createMockRepositoriesFrameworkFiles(); err != nil {
		return err
	}

	data := templates.TemplateData{AppName: cli.GetAppName()}
	if err := cli.createFilesIn("internal/mocks", data, nil, "admin_action_repository.go", "events_recorder.go"); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createPasswordHahserMockFiles() error {
	templateFolderPath := "internal/mocks"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "password_hasher.go.tmpl", "password_hasher.go", data); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createCacheMockFiles() error {
	templateFolderPath := "internal/mocks"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "cache.go.tmpl", "cache.go", data); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createMailerMockFiles() error {
	templateFolderPath := "internal/mocks"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "mailer.go.tmpl", "mailer.go", data); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createTokenMockFiles() error {
	templateFolderPath := "internal/mocks"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "opaque_token_manager.go.tmpl", "opaque_token_manager.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token_generator.go.tmpl", "token_generator.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "attempt_limiter.go.tmpl", "attempt_limiter.go", data); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createMockRepositoriesFrameworkFiles() error {
	templateFolderPath := "internal/mocks"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "token_repository.go.tmpl", "token_repository.go", data); err != nil {
		return err
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "user_repository.go.tmpl", "user_repository.go", data); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createTransactorMockFiles() error {
	templateFolderPath := "internal/mocks"

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "transactor.go.tmpl", "transactor.go", data); err != nil {
		return err
	}

	return nil
}
