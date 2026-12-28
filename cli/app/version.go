package app

import "runtime/debug"

// DevelVersion is the version of a CLI built without a module version, such
// as one run by "go run" or by the tests.
const DevelVersion = "devel"

// buildVersion returns the version of the running CLI, which Go stamps into
// the binary: the tag it was installed from, with
// "go install github.com/tiagocosta/shipwave@v0.1.1", or the pseudo-version
// of a build from a clone of the repository.
func buildVersion() string {
	return versionOf(debug.ReadBuildInfo())
}

// versionOf returns the module version of info, or DevelVersion when the
// binary has none.
func versionOf(info *debug.BuildInfo, ok bool) string {
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return DevelVersion
	}
	return info.Main.Version
}
