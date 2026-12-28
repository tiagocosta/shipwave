// Package testutil holds test helpers shared by the Shipwave CLI packages.
package testutil

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fatih/color"
	"github.com/stretchr/testify/require"
)

// IsolateEnv snapshots the process environment and restores it when the test
// ends. Loading a project config with godotenv writes into the environment.
func IsolateEnv(t *testing.T) {
	t.Helper()
	saved := os.Environ()
	t.Cleanup(func() {
		os.Clearenv()
		for _, kv := range saved {
			k, v, _ := strings.Cut(kv, "=")
			_ = os.Setenv(k, v)
		}
	})
}

// CaptureOutput redirects the CLI messages printed with fatih/color to a
// buffer, without colors, until the test ends.
func CaptureOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	savedOutput, savedNoColor := color.Output, color.NoColor
	color.Output, color.NoColor = buf, true
	t.Cleanup(func() {
		color.Output, color.NoColor = savedOutput, savedNoColor
	})
	return buf
}

// FakeGo puts a fake "go" binary first in PATH, so the code under test does not
// run the real go tool. It logs each call, writes go.mod on "mod init", fails
// "mod tidy" when go.mod is missing, and fails the call named in the
// FAKE_GO_FAIL env var (e.g. "mod init"). It returns the log path.
func FakeGo(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake go binary requires a POSIX shell")
	}

	binDir := t.TempDir()
	logPath := filepath.Join(binDir, "go.log")
	script := `#!/bin/sh
echo "$@" >> "` + logPath + `"
if [ -n "$FAKE_GO_FAIL" ] && [ "$1 $2" = "$FAKE_GO_FAIL" ]; then
	echo "fake failure" >&2
	exit 1
fi
case "$1 $2" in
"mod init")
	sleep 0.2
	echo "module $3" > go.mod
	;;
"mod tidy")
	if [ ! -f go.mod ]; then
		echo "go: go.mod file not found" >&2
		exit 1
	fi
	;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "go"), []byte(script), 0o755))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return logPath
}

// GoCalls returns the arguments of each call made to the fake go binary, in order.
func GoCalls(t *testing.T, logPath string) []string {
	t.Helper()
	b, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}
