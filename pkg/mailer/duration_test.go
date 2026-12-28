package mailer

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type durationTestSuite struct {
	suite.Suite
}

func TestDurationTestSuite(t *testing.T) {
	suite.Run(t, new(durationTestSuite))
}

func (suite *durationTestSuite) TestHumanizeDurationSingleUnit() {
	cases := map[time.Duration]string{
		time.Second:        "1 second",
		45 * time.Second:   "45 seconds",
		time.Minute:        "1 minute",
		15 * time.Minute:   "15 minutes",
		time.Hour:          "1 hour",
		24 * time.Hour:     "1 day",
		7 * 24 * time.Hour: "7 days",
	}

	for d, want := range cases {
		suite.Equal(want, HumanizeDuration(d), d.String())
	}
}

func (suite *durationTestSuite) TestHumanizeDurationMultipleUnits() {
	cases := map[time.Duration]string{
		90 * time.Minute:                           "1 hour and 30 minutes",
		26*time.Hour + 30*time.Minute:              "1 day, 2 hours and 30 minutes",
		time.Hour + 5*time.Second:                  "1 hour and 5 seconds",
		2*24*time.Hour + time.Minute + time.Second: "2 days, 1 minute and 1 second",
	}

	for d, want := range cases {
		suite.Equal(want, HumanizeDuration(d), d.String())
	}
}

func (suite *durationTestSuite) TestHumanizeDurationRoundsToSeconds() {
	suite.Equal("15 minutes", HumanizeDuration(15*time.Minute+400*time.Millisecond))
	suite.Equal("1 minute and 1 second", HumanizeDuration(time.Minute+600*time.Millisecond))
}

func (suite *durationTestSuite) TestHumanizeDurationUnderOneSecond() {
	for _, d := range []time.Duration{0, -time.Minute, 499 * time.Millisecond} {
		suite.Equal("less than a second", HumanizeDuration(d), d.String())
	}
}
