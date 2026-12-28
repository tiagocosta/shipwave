package logx

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type requestsTestSuite struct {
	suite.Suite
}

func TestRequestsTestSuite(t *testing.T) {
	suite.Run(t, new(requestsTestSuite))
}

func (suite *requestsTestSuite) Test_GivenAMode_WhenParseRequestMode_ThenIt() {
	for given, want := range map[string]RequestMode{
		"all": AllRequests, "failed": FailedRequests, "none": NoRequests, " FAILED ": FailedRequests,
	} {
		mode, err := ParseRequestMode(given)
		suite.Require().NoError(err, given)
		suite.Equal(want, mode, given)
	}
}

func (suite *requestsTestSuite) Test_GivenAnUnknownMode_WhenParseRequestMode_ThenInvalid() {
	for _, given := range []string{"", "errors", "some"} {
		_, err := ParseRequestMode(given)
		suite.ErrorIs(err, ErrInvalidRequestMode, given)
		suite.Contains(err.Error(), `"`+given+`"`, "the error names the value")
	}
}

func (suite *requestsTestSuite) Test_GivenEachMode_WhenLogs_ThenItTakesItsRequests() {
	const slow = 500 * time.Millisecond
	cases := map[string]struct {
		which  Requests
		failed bool
		took   time.Duration
		want   bool
	}{
		"zero value, fine":          {Requests{}, false, time.Millisecond, true},
		"all, fine":                 {Requests{Mode: AllRequests, Slow: slow}, false, time.Millisecond, true},
		"all, failed":               {Requests{Mode: AllRequests}, true, time.Millisecond, true},
		"failed, fine":              {Requests{Mode: FailedRequests, Slow: slow}, false, time.Millisecond, false},
		"failed, failed":            {Requests{Mode: FailedRequests, Slow: slow}, true, time.Millisecond, true},
		"failed, just under slow":   {Requests{Mode: FailedRequests, Slow: slow}, false, slow - 1, false},
		"failed, slow":              {Requests{Mode: FailedRequests, Slow: slow}, false, slow, true},
		"failed, no slow, takes 1h": {Requests{Mode: FailedRequests}, false, time.Hour, false},
		"none, failed and slow":     {Requests{Mode: NoRequests, Slow: slow}, true, time.Hour, false},
	}
	for name, tc := range cases {
		suite.Equal(tc.want, tc.which.Logs(tc.failed, tc.took), name)
	}
}
