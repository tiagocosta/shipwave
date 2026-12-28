package app

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

func (cli *ShipwaveCli) runGoModInit(appName string) error {
	return cli.runGoCommand("mod", "init", appName)
}

func (cli *ShipwaveCli) RunGoModTidy() error {
	return cli.runGoCommand("mod", "tidy")
}

// runGoCommand runs the go tool in the project root and waits for it to finish,
// so commands run in order and their failures are reported with their output.
func (cli *ShipwaveCli) runGoCommand(args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Dir = cli.RootPath

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go %s failed: %w\n%s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}

	return nil
}
