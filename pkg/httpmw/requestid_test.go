package httpmw

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

type requestIDTestSuite struct {
	suite.Suite
	// seen is what the handler saw: the id in the context and in the header.
	seen, header string
}

func TestRequestIDTestSuite(t *testing.T) {
	suite.Run(t, new(requestIDTestSuite))
}

func (suite *requestIDTestSuite) serve(sent string) *httptest.ResponseRecorder {
	suite.seen, suite.header = "", ""
	h := RequestID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		suite.seen, _ = requestid.From(r.Context())
		suite.header = r.Header.Get(requestid.Header)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if sent != "" {
		req.Header.Set(requestid.Header, sent)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (suite *requestIDTestSuite) Test_GivenNoId_WhenServe_ThenANewOneIsGivenAndSentBack() {
	rec := suite.serve("")

	suite.Regexp(`^[0-9a-f]{32}$`, suite.seen)
	suite.Equal(suite.seen, rec.Header().Get(requestid.Header))
	suite.Equal(suite.seen, suite.header, "the handlers read the same id in the header")

	first := suite.seen
	suite.serve("")
	suite.NotEqual(first, suite.seen, "each request has its own")
}

func (suite *requestIDTestSuite) Test_GivenAValidId_WhenServe_ThenItIsKept() {
	rec := suite.serve("6f1c2a4e-1b7d-4c8e-9f0a-2b3c4d5e6f70")

	suite.Equal("6f1c2a4e-1b7d-4c8e-9f0a-2b3c4d5e6f70", suite.seen)
	suite.Equal("6f1c2a4e-1b7d-4c8e-9f0a-2b3c4d5e6f70", rec.Header().Get(requestid.Header))
}

func (suite *requestIDTestSuite) Test_GivenAnInvalidId_WhenServe_ThenANewOneReplacesIt() {
	rec := suite.serve(`x" level=ERROR msg="forged`)

	suite.Regexp(`^[0-9a-f]{32}$`, suite.seen)
	suite.Equal(suite.seen, rec.Header().Get(requestid.Header))
	suite.Equal(suite.seen, suite.header, "the invalid one does not reach the handlers")
}

// The records of the request carry its id, those of the middlewares around
// the handler too, with what the handler added to the scope.
func (suite *requestIDTestSuite) Test_GivenTheLogAroundIt_WhenAHandlerAddsTheUser_ThenTheRequestRecordCarriesBoth() {
	log, logs := logtest.New()
	h := Chain(RequestID(), Logger(log, logx.Requests{}))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logx.Add(r.Context(), slog.Int("user_id", 7))
		log.InfoContext(r.Context(), "in the handler")
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(requestid.Header, "r-1")

	h.ServeHTTP(httptest.NewRecorder(), req)

	inside, _ := logs.Find("in the handler")
	suite.Equal(map[string]any{"request_id": "r-1", "user_id": int64(7)}, inside.Attrs)
	request, _ := logs.Find("http request")
	suite.Equal("r-1", request.Attrs["request_id"])
	suite.Equal(int64(7), request.Attrs["user_id"], "added inside, logged outside")
}

func (suite *requestIDTestSuite) Test_GivenTwoRequests_WhenOneAddsTheUser_ThenTheOtherDoesNotCarryIt() {
	log, logs := logtest.New()
	h := Chain(RequestID(), Logger(log, logx.Requests{}))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/me" {
			logx.Add(r.Context(), slog.Int("user_id", 7))
		}
	}))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/me", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))

	records := logs.Records()
	suite.Require().Len(records, 2)
	suite.Contains(records[0].Attrs, "user_id")
	suite.NotContains(records[1].Attrs, "user_id")
	suite.NotEqual(records[0].Attrs["request_id"], records[1].Attrs["request_id"])
}
