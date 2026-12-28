package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/fatih/color"
	"github.com/tiagocosta/shipwave/cli/templates"
)

func (cli *ShipwaveCli) createProjectStructure(folders ProjectFolders) error {
	color.Yellow("creating project structure")
	for _, folder := range folders {
		dir := filepath.Join(cli.RootPath, folder)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			err = fmt.Errorf("error while creating folder %s: %w", dir, err)
			color.Red("error: %v", err)
			return err
		}
	}
	color.Green("done!")

	return nil
}

// fullFileOptions returns the options to create a file that has a basic and a
// full (auth) version: the full version replaces the basic one NewApp created.
func fullFileOptions(full bool) []templates.CreateOption {
	if full {
		return []templates.CreateOption{templates.Overwrite()}
	}
	return nil
}

func (cli *ShipwaveCli) createMainFile(full bool) error {
	templateFolderPath := "cmd"

	data := templates.TemplateData{
		AppName:   cli.GetAppName(),
		Full:      full,
		GRPC:      cli.usesGRPC(),
		Messaging: cli.usesMessaging(),
		Tracing:   cli.usesTracing(),
		Metrics:   cli.usesMetrics(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "main.go.tmpl", "main.go", data, fullFileOptions(full)...); err != nil {
		return err
	}

	return nil
}

func (cli *ShipwaveCli) createDotEnvFile(appFullName, projectName string) error {
	templateFolderPath := ""

	data := templates.TemplateData{
		AppName:     appFullName,
		ProjectName: projectName,
		GRPC:        cli.usesGRPC(),
		Messaging:   cli.usesMessaging(),
		Tracing:     cli.usesTracing(),
		Metrics:     cli.usesMetrics(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "env.tmpl", ".env", data); err != nil {
		return err
	}

	return nil
}

// createGitignoreFile creates the project's .gitignore. The template has no
// leading dot because go:embed skips dot files in embedded folders.
func (cli *ShipwaveCli) createGitignoreFile() error {
	return templates.CreateFileFromTemplate(cli.RootPath, "", "gitignore.tmpl", ".gitignore", nil)
}

// createDockerFiles creates the images of the project: the Dockerfile of the
// app, the Dockerfile.migrate of its migrations and the .dockerignore of both
// (dockerignore.tmpl, without the dot go:embed skips).
func (cli *ShipwaveCli) createDockerFiles(projectName string) error {
	data := templates.TemplateData{
		ProjectName: projectName,
		GRPC:        cli.usesGRPC(),
	}
	for template, file := range map[string]string{
		"Dockerfile.tmpl":         "Dockerfile",
		"Dockerfile.migrate.tmpl": "Dockerfile.migrate",
		"dockerignore.tmpl":       ".dockerignore",
	} {
		if err := templates.CreateFileFromTemplate(cli.RootPath, "", template, file, data); err != nil {
			return err
		}
	}
	return nil
}

// createCIFile creates the workflow of GitHub Actions of the project,
// .github/workflows/ci.yml (ci.yml.tmpl: go:embed skips the dot folders).
func (cli *ShipwaveCli) createCIFile(projectName string) error {
	if err := os.MkdirAll(filepath.Join(cli.RootPath, ".github", "workflows"), 0o755); err != nil {
		return fmt.Errorf("error while creating the folder of the workflows: %w", err)
	}
	return templates.CreateFileAt(cli.RootPath, "root/ci.yml.tmpl", ".github/workflows/ci.yml",
		templates.TemplateData{ProjectName: projectName})
}

// k8sFiles are the templates of deploy/k8s, by the path of their file.
var k8sFiles = map[string]string{
	"kustomization.yaml":          "kustomization.yaml.tmpl",
	"deployment.yaml":             "deployment.yaml.tmpl",
	"service.yaml":                "service.yaml.tmpl",
	"pdb.yaml":                    "pdb.yaml.tmpl",
	"config.env":                  "config.env.tmpl",
	"secrets.env.example":         "secrets.env.example.tmpl",
	"migrate/kustomization.yaml":  "migrate/kustomization.yaml.tmpl",
	"migrate/job.yaml":            "migrate/job.yaml.tmpl",
	"migrate/secrets.env.example": "migrate/secrets.env.example.tmpl",
}

// createK8sFiles creates the manifests of Kubernetes of the project, in
// deploy/k8s: the app, and the Job of its migrations in deploy/k8s/migrate.
func (cli *ShipwaveCli) createK8sFiles(appFullName, projectName string) error {
	if err := os.MkdirAll(filepath.Join(cli.RootPath, "deploy", "k8s", "migrate"), 0o755); err != nil {
		return fmt.Errorf("error while creating the folder of the manifests: %w", err)
	}
	data := templates.TemplateData{
		AppName:     appFullName,
		ProjectName: projectName,
		GRPC:        cli.usesGRPC(),
		Messaging:   cli.usesMessaging(),
		Tracing:     cli.usesTracing(),
		Metrics:     cli.usesMetrics(),
	}
	for file, template := range k8sFiles {
		if err := templates.CreateFileAt(cli.RootPath, "root/k8s/"+template, "deploy/k8s/"+file, data); err != nil {
			return err
		}
	}
	return nil
}

func (cli *ShipwaveCli) createDockerComposeFile(projectName string) error {
	templateFolderPath := ""

	data := templates.TemplateData{
		ProjectName: projectName,
		Messaging:   cli.usesMessaging(),
		Tracing:     cli.usesTracing(),
		Metrics:     cli.usesMetrics(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "docker-compose.yml.tmpl", "docker-compose.yml", data); err != nil {
		return err
	}

	return nil
}

// createMakefileFile creates the Makefile; the full (auth) version, with the
// roles targets, replaces the basic one NewApp created.
func (cli *ShipwaveCli) createMakefileFile(appFullName, projectName string, full bool) error {
	templateFolderPath := ""

	data := templates.TemplateData{
		AppName:     appFullName,
		ProjectName: projectName,
		Full:        full,
		GRPC:        cli.usesGRPC(),
	}

	if err := templates.CreateFileFromTemplate(cli.RootPath, templateFolderPath, "Makefile.tmpl", "Makefile", data, fullFileOptions(full)...); err != nil {
		return err
	}

	return nil
}
