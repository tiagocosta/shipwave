package httpmw

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
)

type recoveryTestSuite struct {
	suite.Suite
	log  *slog.Logger
	logs *logtest.Recorder
}

func TestRecoveryTestSuite(t *testing.T) {
	suite.Run(t, new(recoveryTestSuite))
}

func (suite *recoveryTestSuite) SetupTest() {
	suite.log, suite.logs = logtest.New()
}

func (suite *recoveryTestSuite) serve(h http.HandlerFunc) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	recovery{log: suite.log}.handler(h).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom?token=secret", nil))
	return rec
}

func (suite *recoveryTestSuite) TestPanicBecomesA500() {
	var rec *httptest.ResponseRecorder
	suite.NotPanics(func() {
		rec = suite.serve(func(http.ResponseWriter, *http.Request) { panic("boom") })
	})

	suite.Equal(http.StatusInternalServerError, rec.Code)
	suite.Empty(rec.Body.String(), "the panic is not sent to the client")
	records := suite.logs.Records()
	suite.Require().Len(records, 1)
	suite.Equal(slog.LevelError, records[0].Level)
	suite.Equal("http panic", records[0].Message)
	suite.Equal("GET", records[0].Attrs["method"])
	suite.Equal("/boom", records[0].Attrs["path"], "the query string is not logged")
	suite.Equal("boom", records[0].Attrs["panic"])
	suite.Contains(records[0].Attrs["stack"], "recovery_test.go", "the stack is logged")
	suite.Len(records[0].Attrs, 4)
}

func (suite *recoveryTestSuite) TestAbortHandlerIsNotRecovered() {
	suite.PanicsWithValue(http.ErrAbortHandler, func() {
		suite.serve(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	})
	suite.Empty(suite.logs.Records())
}

func (suite *recoveryTestSuite) TestWithoutPanic() {
	rec := suite.serve(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})

	suite.Equal(http.StatusTeapot, rec.Code)
	suite.Empty(suite.logs.Records())
}
