package app

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/suite"
)

type versionTestSuite struct {
	suite.Suite
}

func TestVersionTestSuite(t *testing.T) {
	suite.Run(t, new(versionTestSuite))
}

func buildInfo(version string) *debug.BuildInfo {
	return &debug.BuildInfo{Main: debug.Module{Path: ShipwaveModule, Version: version}}
}

func (suite *versionTestSuite) Test_GivenABinaryInstalledFromATag_WhenVersionOf_ThenItIsTheTag() {
	suite.Equal("v0.1.1", versionOf(buildInfo("v0.1.1"), true))
}

func (suite *versionTestSuite) Test_GivenABinaryBuiltFromAClone_WhenVersionOf_ThenItIsThePseudoVersion() {
	pseudo := "v0.1.2-0.20261228150000-7dd27668f04d+dirty"

	suite.Equal(pseudo, versionOf(buildInfo(pseudo), true))
}

func (suite *versionTestSuite) Test_GivenABinaryWithoutAModuleVersion_WhenVersionOf_ThenItIsDevel() {
	suite.Equal(DevelVersion, versionOf(buildInfo("(devel)"), true), "go run")
	suite.Equal(DevelVersion, versionOf(buildInfo(""), true))
	suite.Equal(DevelVersion, versionOf(nil, false), "no build information")
}
