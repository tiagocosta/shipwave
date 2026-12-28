package ratelimit

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type limitTestSuite struct {
	suite.Suite
}

func TestLimitTestSuite(t *testing.T) {
	suite.Run(t, new(limitTestSuite))
}

func (suite *limitTestSuite) Test_GivenAValidLimit_WhenParseLimit_ThenGiveItsRequestsAndPeriod() {
	cases := map[string]Limit{
		"20/1m":       {Requests: 20, Period: time.Minute},
		"5/15m":       {Requests: 5, Period: 15 * time.Minute},
		" 100 / 1h ":  {Requests: 100, Period: time.Hour},
		"1/500ms":     {Requests: 1, Period: 500 * time.Millisecond},
		"3/1h30m":     {Requests: 3, Period: 90 * time.Minute},
		"1000000/24h": {Requests: 1000000, Period: 24 * time.Hour},
	}

	for value, want := range cases {
		limit, err := ParseLimit(value)

		suite.Require().NoError(err, value)
		suite.Equal(want, limit, value)
	}
}

func (suite *limitTestSuite) Test_GivenAnInvalidLimit_WhenParseLimit_ThenErrInvalidLimit() {
	for _, value := range []string{"", "20", "20/", "/1m", "x/1m", "20/x", "20/1", "0/1m", "-1/1m", "20/0s", "20/-1m", "20/1m/2"} {
		_, err := ParseLimit(value)

		suite.ErrorIs(err, ErrInvalidLimit, value)
	}
}

func (suite *limitTestSuite) Test_GivenALimit_WhenString_ThenParseLimitReadsItBack() {
	limit := Limit{Requests: 5, Period: 15 * time.Minute}

	parsed, err := ParseLimit(limit.String())

	suite.Require().NoError(err)
	suite.Equal(limit, parsed)
}
