package templates

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/gertd/go-pluralize"
	"github.com/iancoleman/strcase"
)

//go:embed internal/usecase
//go:embed internal/domain
//go:embed internal/framework
//go:embed internal/mocks
//go:embed migrations
//go:embed root
//go:embed cmd
//go:embed proto
var templateFS embed.FS

type TemplateData struct {
	// AppName is the module path, e.g. github.com/acme/shop.
	AppName string
	// ProjectName is the last element of the module path, e.g. shop.
	ProjectName string
	EntityName  string
	Full        bool
	// Database is the database of the project, as DATABASE_TYPE in .env:
	// postgres, mysql or mariadb.
	Database string
	// Router is the HTTP router of the project: std, chi or gin.
	Router string
	// GRPC adds the gRPC server and clients (shipwave new --with-grpc).
	GRPC bool
	// GRPCPackage is the package of a gRPC service in proto/, such as
	// orderitem (shipwave make grpc-service).
	GRPCPackage string
	// Messaging adds the events, the outbox, the relay and the consumers of
	// RabbitMQ (shipwave new --with-messaging).
	Messaging bool
	// Event is the routing key, or pattern, of the events a consumer takes,
	// such as users.activated (shipwave make consumer).
	Event string
	// From is the app that publishes the events a consumer takes: empty for
	// the events of this app.
	From string
	// ClientName is the name of an HTTP service in HTTP_CLIENT_SERVICES,
	// such as order-item; ClientPackage the package of its adapter, such as
	// orderitem; and ClientCode the name in its variables and error codes,
	// such as ORDER_ITEM (shipwave make http-client).
	ClientName    string
	ClientPackage string
	ClientCode    string
	// Tracing adds the OpenTelemetry tracing (shipwave new --with-tracing).
	Tracing bool
	// Metrics adds the OpenTelemetry metrics (shipwave new --with-metrics).
	Metrics bool
	// Users are the users loadtest seeds for the scenarios of the auth, and
	// PasswordHash the bcrypt of their password, made for the project.
	Users        int
	PasswordHash string
}

func Camel(str string) string {
	return strcase.ToCamel(str)
}

func LowerCamel(str string) string {
	return strcase.ToLowerCamel(str)
}

func SnakeCasePlural(str string) string {
	plur := pluralize.NewClient()
	return plur.Plural(strcase.ToSnake(str))
}

// KebabCasePlural is the path of the routes of an entity: order_item is
// order-items.
func KebabCasePlural(str string) string {
	return strcase.ToKebab(SnakeCasePlural(str))
}

// ErrFileExists is returned when the target file already exists and
// CreateFileFromTemplate was not told what to do with it.
var ErrFileExists = errors.New("file already exists")

// existingFile tells CreateFileFromTemplate what to do when the target file exists.
type existingFile int

const (
	failIfExists existingFile = iota
	overwriteIfExists
	skipIfExists
)

// CreateOption changes how CreateFileFromTemplate handles an existing file.
type CreateOption func(*existingFile)

// Overwrite replaces the target file when it exists.
func Overwrite() CreateOption {
	return func(e *existingFile) { *e = overwriteIfExists }
}

// SkipIfExists keeps the target file untouched when it exists, without error.
// Use it for files shared by several generators, such as response.go.
func SkipIfExists() CreateOption {
	return func(e *existingFile) { *e = skipIfExists }
}

// CreateFileFromTemplate renders the embedded template templateFolderPath/templateName
// (root/templateName when templateFolderPath is empty) into
// rootPath/templateFolderPath/fileName.
//
// By default an existing file is never replaced: ErrFileExists is returned,
// unless Overwrite or SkipIfExists is given. The template is rendered in memory
// first, so a failing template leaves no partial file behind, and an
// overwritten file is replaced only once the new content is fully written.
// Go files are formatted with gofmt, and rejected when they are not valid Go.
func CreateFileFromTemplate(rootPath, templateFolderPath, templateName, fileName string, data any, opts ...CreateOption) error {
	fromTemplate := path.Join("root", templateName)
	targetFile := filepath.Join(rootPath, fileName)
	if templateFolderPath != "" {
		fromTemplate = path.Join(templateFolderPath, templateName)
		targetFile = filepath.Join(rootPath, filepath.FromSlash(templateFolderPath), fileName)
	}

	return createFile(fromTemplate, targetFile, data, opts...)
}

// CreateFileAt renders the embedded template templatePath into
// rootPath/targetPath, both slash-separated, as CreateFileFromTemplate does.
// Use it when the file does not go in the folder of its template.
func CreateFileAt(rootPath, templatePath, targetPath string, data any, opts ...CreateOption) error {
	return createFile(templatePath, filepath.Join(rootPath, filepath.FromSlash(targetPath)), data, opts...)
}

func createFile(fromTemplate, targetFile string, data any, opts ...CreateOption) error {
	mode := failIfExists
	for _, opt := range opts {
		opt(&mode)
	}

	funcMap := template.FuncMap{
		"camel":       Camel,
		"lowerCamel":  LowerCamel,
		"snakePlural": SnakeCasePlural,
		"kebabPlural": KebabCasePlural,
	}

	wrap := func(err error) error {
		return fmt.Errorf("failed to create %s file: %w", filepath.Base(targetFile), err)
	}

	if mode == skipIfExists {
		if _, err := os.Stat(targetFile); err == nil {
			return nil
		}
	}

	tmpl, err := template.New(path.Base(fromTemplate)).Funcs(funcMap).ParseFS(templateFS, fromTemplate)
	if err != nil {
		return wrap(err)
	}

	var content bytes.Buffer
	if err := tmpl.Execute(&content, data); err != nil {
		return wrap(err)
	}

	output := content.Bytes()
	if strings.HasSuffix(targetFile, ".go") {
		// generated code is gofmt-formatted, whatever the template indentation
		output, err = format.Source(output)
		if err != nil {
			return wrap(fmt.Errorf("the generated code is not valid Go: %w", err))
		}
	}

	if mode == overwriteIfExists {
		err = replaceFile(targetFile, output)
	} else {
		err = createNewFile(targetFile, output)
	}
	if err != nil {
		return wrap(err)
	}

	return nil
}

// createNewFile writes content to a file that must not exist yet. The check
// and the creation are a single atomic step (O_EXCL).
func createNewFile(target string, content []byte) error {
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrFileExists, target)
	}
	if err != nil {
		return err
	}

	_, writeErr := f.Write(content)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(target)
		return err
	}

	return nil
}

// replaceFile writes content to a temp file next to target and renames it over
// target, so target is either left untouched or fully replaced. The
// permissions of an existing target are kept.
func replaceFile(target string, content []byte) error {
	perm := os.FileMode(0o644)
	if info, err := os.Stat(target); err == nil {
		perm = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()

	_, writeErr := tmp.Write(content)
	chmodErr := tmp.Chmod(perm)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, chmodErr, closeErr); err != nil {
		_ = os.Remove(tmpName)
		return err
	}

	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}

	return nil
}
