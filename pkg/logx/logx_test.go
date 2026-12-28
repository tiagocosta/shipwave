package logx

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/suite"
)

type logxTestSuite struct {
	suite.Suite
}

func TestLogxTestSuite(t *testing.T) {
	suite.Run(t, new(logxTestSuite))
}

func (suite *logxTestSuite) Test_GivenALevel_WhenParseLevel_ThenItsSlogLevel() {
	for given, want := range map[string]slog.Level{
		"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
		"DEBUG": slog.LevelDebug, " Warn ": slog.LevelWarn,
	} {
		level, err := ParseLevel(given)
		suite.Require().NoError(err, given)
		suite.Equal(want, level, given)
	}
}

func (suite *logxTestSuite) Test_GivenAnUnknownLevel_WhenParseLevel_ThenInvalid() {
	for _, given := range []string{"", "warning", "trace", "0"} {
		_, err := ParseLevel(given)
		suite.ErrorIs(err, ErrInvalidLevel, given)
		suite.Contains(err.Error(), `"`+given+`"`, "the error names the value")
	}
}

func (suite *logxTestSuite) Test_GivenAFormat_WhenParseFormat_ThenIt() {
	for given, want := range map[string]Format{"text": Text, "json": JSON, "JSON": JSON, " Text ": Text} {
		format, err := ParseFormat(given)
		suite.Require().NoError(err, given)
		suite.Equal(want, format, given)
	}
}

func (suite *logxTestSuite) Test_GivenAnUnknownFormat_WhenParseFormat_ThenInvalid() {
	for _, given := range []string{"", "logfmt", "yaml"} {
		_, err := ParseFormat(given)
		suite.ErrorIs(err, ErrInvalidFormat, given)
		suite.Contains(err.Error(), `"`+given+`"`)
	}
}

func (suite *logxTestSuite) Test_GivenJSON_WhenNew_ThenOneObjectPerRecord() {
	var out bytes.Buffer
	logger := New(&out, slog.LevelInfo, JSON)

	logger.Info("server started", "port", 8080)

	var record map[string]any
	suite.Require().NoError(json.Unmarshal(out.Bytes(), &record), out.String())
	suite.Equal("INFO", record["level"])
	suite.Equal("server started", record["msg"])
	suite.Equal(float64(8080), record["port"])
}

func (suite *logxTestSuite) Test_GivenText_WhenNew_ThenKeyValuePairs() {
	var out bytes.Buffer
	logger := New(&out, slog.LevelInfo, Text)

	logger.Info("server started", "port", 8080)

	suite.Regexp(`^time=\S+ level=INFO msg="server started" port=8080\n$`, out.String())
}

func (suite *logxTestSuite) Test_GivenALevel_WhenNew_ThenTheRecordsBelowAreLeftOut() {
	var out bytes.Buffer
	logger := New(&out, slog.LevelWarn, Text)

	logger.Info("left out")
	logger.Warn("kept")

	suite.NotContains(out.String(), "left out")
	suite.Contains(out.String(), "kept")
}
