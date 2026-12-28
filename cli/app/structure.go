package app

import "fmt"

type ProjectFolders = []string

const (
	InternalFolder   = "internal"
	CmdFolder        = "cmd"
	TmpFolder        = "tmp"
	LogsFolder       = "logs"
	MigrationsFolder = "migrations"
	FrameworkFolder  = "framework"
	RepositoryFolder = "repository"
	HttpFolder       = "http"
)

var Folders = ProjectFolders{
	CmdFolder,
	TmpFolder,
	MigrationsFolder,
	LogsFolder,
	fmt.Sprintf("%s/%s", InternalFolder, "domain"),
	fmt.Sprintf("%s/%s", InternalFolder, "usecase"),
	fmt.Sprintf("%s/%s", InternalFolder, "mocks"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "engine"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "config"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "server"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "database"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "auth"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "crypto"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "mail"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, "models"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, HttpFolder),
	fmt.Sprintf("%s/%s/%s/%s", InternalFolder, FrameworkFolder, HttpFolder, "handlers"),
	fmt.Sprintf("%s/%s/%s/%s", InternalFolder, FrameworkFolder, HttpFolder, "middlewares"),
	fmt.Sprintf("%s/%s/%s/%s", InternalFolder, FrameworkFolder, HttpFolder, "routes"),
	fmt.Sprintf("%s/%s/%s", InternalFolder, FrameworkFolder, RepositoryFolder),
	fmt.Sprintf("%s/%s/%s/%s", InternalFolder, FrameworkFolder, RepositoryFolder, "gorm"),
	fmt.Sprintf("%s/%s/%s/%s", InternalFolder, FrameworkFolder, RepositoryFolder, "sql"),
}
