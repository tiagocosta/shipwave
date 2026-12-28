package env

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type level int8

type envTestSuite struct {
	suite.Suite
	r *Reader
}

func TestEnvTestSuite(t *testing.T) {
	suite.Run(t, new(envTestSuite))
}

func (suite *envTestSuite) SetupTest() {
	suite.r = &Reader{}
}

func (suite *envTestSuite) unsetAfterTest(keys ...string) {
	for _, key := range keys {
		suite.Require().NoError(os.Unsetenv(key))
		suite.T().Cleanup(func() { _ = os.Unsetenv(key) })
	}
}

func (suite *envTestSuite) TestLoad() {
	envFile := filepath.Join(suite.T().TempDir(), ".env")
	content := `# comment line
SHIPWAVE_TEST_APP_NAME=github.com/tiagocosta/myapp
SHIPWAVE_TEST_PORT=4000
SHIPWAVE_TEST_QUOTED="localhost:6380"
SHIPWAVE_TEST_EMPTY=
`
	suite.Require().NoError(os.WriteFile(envFile, []byte(content), 0o644))
	suite.unsetAfterTest("SHIPWAVE_TEST_APP_NAME", "SHIPWAVE_TEST_QUOTED", "SHIPWAVE_TEST_EMPTY")
	suite.T().Setenv("SHIPWAVE_TEST_PORT", "8080")

	suite.Require().NoError(Load(envFile))

	suite.Equal("github.com/tiagocosta/myapp", os.Getenv("SHIPWAVE_TEST_APP_NAME"))
	suite.Equal("localhost:6380", os.Getenv("SHIPWAVE_TEST_QUOTED"), "quotes are removed")
	suite.Equal("8080", os.Getenv("SHIPWAVE_TEST_PORT"), "the environment overrides the file")
	value, ok := os.LookupEnv("SHIPWAVE_TEST_EMPTY")
	suite.True(ok)
	suite.Empty(value)
}

func (suite *envTestSuite) TestLoadMissingFile() {
	suite.Error(Load(filepath.Join(suite.T().TempDir(), ".env")))
}

func (suite *envTestSuite) TestGet() {
	suite.T().Setenv("SHIPWAVE_TEST_VALUE", "  \tvalue \n")
	suite.unsetAfterTest("SHIPWAVE_TEST_NOT_SET")

	suite.Equal("value", Get("SHIPWAVE_TEST_VALUE"), "spaces are removed")
	suite.Empty(Get("SHIPWAVE_TEST_NOT_SET"))
}

func (suite *envTestSuite) TestString() {
	suite.T().Setenv("SHIPWAVE_TEST_SET", " shop ")
	suite.T().Setenv("SHIPWAVE_TEST_BLANK", "  ")
	suite.unsetAfterTest("SHIPWAVE_TEST_NOT_SET")

	suite.Equal("shop", suite.r.String("SHIPWAVE_TEST_SET", "def"))
	suite.Equal("def", suite.r.String("SHIPWAVE_TEST_BLANK", "def"))
	suite.Equal("def", suite.r.String("SHIPWAVE_TEST_NOT_SET", "def"))
	suite.NoError(suite.r.Err())
}

func (suite *envTestSuite) TestBool() {
	for value, want := range map[string]bool{"true": true, "TRUE": true, "1": true, " t ": true, "false": false, "0": false, "F": false} {
		suite.T().Setenv("SHIPWAVE_TEST_BOOL", value)

		suite.Equal(want, suite.r.Bool("SHIPWAVE_TEST_BOOL", !want), "%q", value)
	}
	suite.T().Setenv("SHIPWAVE_TEST_BOOL", "")
	suite.True(suite.r.Bool("SHIPWAVE_TEST_BOOL", true), "empty is the default")
	suite.NoError(suite.r.Err())
}

func (suite *envTestSuite) TestDuration() {
	for value, want := range map[string]time.Duration{
		"30s":   30 * time.Second,
		" 15m ": 15 * time.Minute,
		"1h30m": 90 * time.Minute,
		"500ms": 500 * time.Millisecond,
		"0":     0,
		"-1s":   -time.Second,
	} {
		suite.T().Setenv("SHIPWAVE_TEST_DURATION", value)

		suite.Equal(want, suite.r.Duration("SHIPWAVE_TEST_DURATION", time.Hour), "%q", value)
	}
	suite.T().Setenv("SHIPWAVE_TEST_DURATION", "")
	suite.Equal(time.Hour, suite.r.Duration("SHIPWAVE_TEST_DURATION", time.Hour), "empty is the default")
	suite.NoError(suite.r.Err())
}

func (suite *envTestSuite) TestList() {
	for value, want := range map[string][]string{
		"a,b,c":     {"a", "b", "c"},
		" a , b ":   {"a", "b"},
		"a,,b,":     {"a", "b"},
		"single":    {"single"},
		"":          nil,
		" , ,":      nil,
		"a b, c d ": {"a b", "c d"},
	} {
		suite.T().Setenv("SHIPWAVE_TEST_LIST", value)

		suite.Equal(want, suite.r.List("SHIPWAVE_TEST_LIST"), "%q", value)
	}
	suite.NoError(suite.r.Err())
}

func (suite *envTestSuite) TestInt() {
	suite.T().Setenv("SHIPWAVE_TEST_INT", " -7 ")
	suite.Equal(-7, Int(suite.r, "SHIPWAVE_TEST_INT", 1))

	suite.T().Setenv("SHIPWAVE_TEST_INT", "127")
	suite.Equal(level(127), Int(suite.r, "SHIPWAVE_TEST_INT", level(1)), "a type based on an integer")

	suite.T().Setenv("SHIPWAVE_TEST_INT", "")
	suite.Equal(1, Int(suite.r, "SHIPWAVE_TEST_INT", 1), "empty is the default")
	suite.NoError(suite.r.Err())
}

func (suite *envTestSuite) TestUint() {
	suite.T().Setenv("SHIPWAVE_TEST_UINT", "65535")
	suite.Equal(uint16(65535), Uint(suite.r, "SHIPWAVE_TEST_UINT", uint16(1)))

	suite.T().Setenv("SHIPWAVE_TEST_UINT", "")
	suite.Equal(uint32(250), Uint(suite.r, "SHIPWAVE_TEST_UINT", uint32(250)), "empty is the default")
	suite.NoError(suite.r.Err())
}

// A value that is set but invalid is not replaced by the default in silence:
// the error names the variable and the value.
func (suite *envTestSuite) TestInvalidValuesAreErrors() {
	suite.T().Setenv("SHIPWAVE_TEST_BOOL", "yes")
	suite.T().Setenv("SHIPWAVE_TEST_DURATION", "30")
	suite.T().Setenv("SHIPWAVE_TEST_INT", "1.5")
	suite.T().Setenv("SHIPWAVE_TEST_SMALL", "128")
	suite.T().Setenv("SHIPWAVE_TEST_UINT", "-1")
	suite.T().Setenv("SHIPWAVE_TEST_BIG", "4294967296")

	suite.True(suite.r.Bool("SHIPWAVE_TEST_BOOL", true))
	suite.Equal(time.Minute, suite.r.Duration("SHIPWAVE_TEST_DURATION", time.Minute))
	suite.Equal(4, Int(suite.r, "SHIPWAVE_TEST_INT", 4))
	suite.Equal(int8(3), Int(suite.r, "SHIPWAVE_TEST_SMALL", int8(3)))
	suite.Equal(uint32(250), Uint(suite.r, "SHIPWAVE_TEST_UINT", uint32(250)))
	suite.Equal(uint32(250), Uint(suite.r, "SHIPWAVE_TEST_BIG", uint32(250)))

	suite.Equal([]string{
		`SHIPWAVE_TEST_BOOL: invalid boolean "yes", want true or false`,
		`SHIPWAVE_TEST_DURATION: invalid duration "30", want a number with a unit (ms, s, m, h), e.g. 30s, 15m or 168h`,
		`SHIPWAVE_TEST_INT: invalid integer "1.5"`,
		`SHIPWAVE_TEST_SMALL: invalid integer "128": out of range`,
		`SHIPWAVE_TEST_UINT: invalid non-negative integer "-1"`,
		`SHIPWAVE_TEST_BIG: invalid non-negative integer "4294967296": out of range`,
	}, strings.Split(suite.r.Err().Error(), "\n"))
}

func (suite *envTestSuite) TestFail() {
	suite.NoError(suite.r.Err())

	suite.r.Fail("%s: required for the service %q", "GRPC_CLIENT_BILLING_TARGET", "billing")
	suite.r.Fail("second")

	suite.EqualError(suite.r.Err(), "GRPC_CLIENT_BILLING_TARGET: required for the service \"billing\"\nsecond")
}
