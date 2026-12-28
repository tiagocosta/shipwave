package app

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
	"golang.org/x/crypto/bcrypt"
)

const (
	// loadtestUsers are the users of loadtest/seed/users.sql, the accounts of
	// the auth scenarios of make load.
	loadtestUsers = 2000
	// loadtestPassword is their password, the PASSWORD of loadtest/k6/auth.js.
	loadtestPassword = "Load-test-123"
	// loadtestPasswordCost is the cost of bcrypt of the app (the
	// crypto.NewBcryptHasher of the engine), so a login costs what it costs
	// in production.
	loadtestPasswordCost = 12
)

// loadtestFiles are the templates of loadtest, by the path of their file.
var loadtestFiles = map[string]string{
	"compose.yaml":         "compose.yaml.tmpl",
	"load.env":             "load.env.tmpl",
	"k6/lib.js":            "k6/lib.js.tmpl",
	"k6/smoke.js":          "k6/smoke.js.tmpl",
	"k6/custom.js.example": "k6/custom.js.example.tmpl",
}

// loadtestAuthFiles are those of the auth: the seeded users and the scenarios
// that log them in.
var loadtestAuthFiles = map[string]string{
	"seed/users.sql": "seed/users.sql.tmpl",
	"k6/auth.js":     "k6/auth.js.tmpl",
	"k6/login.js":    "k6/login.js.tmpl",
	"k6/read.js":     "k6/read.js.tmpl",
	"k6/refresh.js":  "k6/refresh.js.tmpl",
}

// createLoadtestFiles creates the load test of the project, in loadtest: the
// stack of make load, beside docker-compose.yml, and the scenarios of k6.
// With full (the auth), it adds the seeded users and their scenarios, and
// replaces the files of the stack, which seed them.
func (cli *ShipwaveCli) createLoadtestFiles(projectName string, full bool) error {
	for _, dir := range []string{"k6", "seed"} {
		if err := os.MkdirAll(filepath.Join(cli.RootPath, "loadtest", dir), 0o755); err != nil {
			return fmt.Errorf("error while creating the folder of the load test: %w", err)
		}
	}
	data := templates.TemplateData{
		ProjectName: projectName,
		Full:        full,
		Messaging:   cli.usesMessaging(),
		Tracing:     cli.usesTracing(),
		Metrics:     cli.usesMetrics(),
		Users:       loadtestUsers,
	}
	files := loadtestFiles
	if full {
		hash, err := bcrypt.GenerateFromPassword([]byte(loadtestPassword), loadtestPasswordCost)
		if err != nil {
			return fmt.Errorf("error while hashing the password of the load test users: %w", err)
		}
		data.PasswordHash = string(hash)
		files = maps.Clone(loadtestFiles)
		maps.Copy(files, loadtestAuthFiles)
	}
	for file, template := range files {
		if err := templates.CreateFileAt(cli.RootPath, "root/loadtest/"+template, "loadtest/"+file, data, fullFileOptions(full)...); err != nil {
			return err
		}
	}
	return nil
}
