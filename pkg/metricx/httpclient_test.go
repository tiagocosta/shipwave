package metricx_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/httpclient"
	"github.com/tiagocosta/shipwave/pkg/metricx"
	"github.com/tiagocosta/shipwave/pkg/metricx/metrictest"
)

type httpClientTestSuite struct {
	suite.Suite
	provider *metricx.Provider
	measured *metrictest.Recorder
}

func TestHTTPClientTestSuite(t *testing.T) {
	suite.Run(t, new(httpClientTestSuite))
}

func (suite *httpClientTestSuite) SetupTest() {
	suite.provider, suite.measured = metrictest.New(suite.T())
}

// client is the client of the service "billing", at url.
func (suite *httpClientTestSuite) client(settings httpclient.Settings, url string) *httpclient.Client {
	settings.BaseURL = url
	client, err := httpclient.New(settings, httpclient.WithTransport(metricx.HTTPClient(suite.provider, "billing")))
	suite.Require().NoError(err)
	return client
}

func (suite *httpClientTestSuite) serve(handler http.HandlerFunc) string {
	server := httptest.NewServer(handler)
	suite.T().Cleanup(server.Close)
	return server.URL
}

func (suite *httpClientTestSuite) Test_GivenRequestsToAService_WhenSent_ThenTheyAreMeasuredByServiceMethodAndStatus() {
	client := suite.client(httpclient.Settings{}, suite.serve(func(http.ResponseWriter, *http.Request) {}))

	for _, path := range []string{"/invoices/7", "/invoices/8?key=s3cret"} {
		suite.Require().NoError(client.Do(context.Background(), http.MethodGet, path, nil, nil))
	}

	points := suite.measured.Histogram(metricx.HTTPClientDuration)
	suite.Require().Len(points, 1, "one series, whatever the path")
	suite.Equal(map[string]any{
		"service.peer.name": "billing", "http.request.method": "GET", "http.response.status_code": int64(200),
	}, points[0].Attrs)
	suite.Equal(uint64(2), points[0].Count)
	suite.Equal(metricx.DurationBuckets, points[0].Bounds)
	suite.Equal("s", suite.measured.Metrics()[metricx.HTTPClientDuration].Unit)
}

func (suite *httpClientTestSuite) Test_GivenRetriesAndABreaker_WhenTheServiceFails_ThenOnlyTheAttemptsSentAreMeasured() {
	client := suite.client(httpclient.Settings{RetryMax: 1, BreakerFailures: 2}, suite.serve(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	suite.Error(client.Do(context.Background(), http.MethodGet, "/", nil, nil))

	suite.ErrorIs(client.Do(context.Background(), http.MethodGet, "/", nil, nil), httpclient.ErrCircuitOpen)

	points := suite.measured.Histogram(metricx.HTTPClientDuration)
	suite.Require().Len(points, 1)
	suite.Equal(uint64(2), points[0].Count, "the request and its retry")
	suite.Equal("503", points[0].Attrs["error.type"])
	suite.Equal(int64(503), points[0].Attrs["http.response.status_code"])
}

func (suite *httpClientTestSuite) Test_GivenNoAnswer_WhenSent_ThenItIsMeasuredByTheKindOfError() {
	slow := suite.serve(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	for want, url := range map[string]string{"timeout": slow, "network": down.URL} {
		suite.SetupTest()
		suite.Error(suite.client(httpclient.Settings{Timeout: 100 * time.Millisecond}, url).
			Do(context.Background(), http.MethodPost, "/", nil, nil))

		points := suite.measured.Histogram(metricx.HTTPClientDuration)
		suite.Require().Len(points, 1, want)
		suite.Equal(map[string]any{"service.peer.name": "billing", "http.request.method": "POST", "error.type": want}, points[0].Attrs)
	}
}

func (suite *httpClientTestSuite) Test_GivenNoProvider_WhenSent_ThenNothingIsMeasured() {
	var off *metricx.Provider
	url := suite.serve(func(http.ResponseWriter, *http.Request) {})
	client, err := httpclient.New(httpclient.Settings{BaseURL: url}, httpclient.WithTransport(metricx.HTTPClient(off, "billing")))
	suite.Require().NoError(err)

	suite.NoError(client.Do(context.Background(), http.MethodGet, "/", nil, nil))
}
