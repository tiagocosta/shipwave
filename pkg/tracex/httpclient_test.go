package tracex

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/httpclient"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type httpClientTestSuite struct {
	suite.Suite
	spans    *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
}

func TestHTTPClientTestSuite(t *testing.T) {
	suite.Run(t, new(httpClientTestSuite))
}

func (suite *httpClientTestSuite) SetupTest() {
	suite.spans = tracetest.NewSpanRecorder()
	suite.provider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(suite.spans))
}

// client is the client of the service "billing", served by handler.
func (suite *httpClientTestSuite) client(settings httpclient.Settings, handler http.HandlerFunc) *httpclient.Client {
	server := httptest.NewServer(handler)
	suite.T().Cleanup(server.Close)
	settings.BaseURL = server.URL + "/v1"
	client, err := httpclient.New(settings, httpclient.WithTransport(HTTPClient(suite.provider, "billing")))
	suite.Require().NoError(err)
	return client
}

func (suite *httpClientTestSuite) Test_GivenARequestInsideASpan_WhenSent_ThenItsSpanIsAChildAndTheServiceContinuesTheTrace() {
	var got http.Header
	client := suite.client(httpclient.Settings{}, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header
		_, _ = w.Write([]byte(`{}`))
	})
	member, err := baggage.NewMember("user", "ana")
	suite.Require().NoError(err)
	bag, err := baggage.New(member)
	suite.Require().NoError(err)
	ctx, parent := suite.provider.Tracer("test").Start(baggage.ContextWithBaggage(context.Background(), bag), "request")

	suite.Require().NoError(client.Do(ctx, http.MethodGet, "/invoices/7?key=s3cret", nil, &struct{}{}))

	suite.Require().Len(suite.spans.Ended(), 1)
	span := suite.spans.Ended()[0]
	suite.Equal("GET billing", span.Name(), "no path: each id would make a name")
	suite.Equal(trace.SpanKindClient, span.SpanKind())
	suite.Equal(parent.SpanContext().SpanID(), span.Parent().SpanID())
	suite.Equal(codes.Unset, span.Status().Code)
	attributes := attrs(span)
	suite.Equal("billing", attributes["service.peer.name"].AsString())
	suite.Equal("GET", attributes["http.request.method"].AsString())
	suite.Equal(int64(200), attributes["http.response.status_code"].AsInt64())
	suite.Equal("127.0.0.1", attributes["server.address"].AsString())
	suite.NotZero(attributes["server.port"].AsInt64())
	suite.True(strings.HasSuffix(attributes["url.full"].AsString(), "/v1/invoices/7"), "without the query: %s", attributes["url.full"].AsString())
	suite.Equal("00-"+span.SpanContext().TraceID().String()+"-"+span.SpanContext().SpanID().String()+"-01", got.Get("traceparent"))
	suite.Empty(got.Get("baggage"), "the service may be someone else's")
}

func (suite *httpClientTestSuite) Test_GivenARequestThatIsRetried_WhenSent_ThenEachAttemptIsASpan() {
	calls := 0
	client := suite.client(httpclient.Settings{RetryMax: 1}, func(w http.ResponseWriter, _ *http.Request) {
		if calls++; calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})

	suite.Require().NoError(client.Do(context.Background(), http.MethodGet, "/", nil, nil))

	spans := suite.spans.Ended()
	suite.Require().Len(spans, 2)
	suite.Equal(codes.Error, spans[0].Status().Code)
	suite.Equal("503", attr(spans[0], "error.type"))
	suite.Equal(codes.Unset, spans[1].Status().Code)
}

func (suite *httpClientTestSuite) Test_GivenAnOpenCircuit_WhenARequestIsStopped_ThenItHasNoSpan() {
	client := suite.client(httpclient.Settings{BreakerFailures: 1}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	suite.Error(client.Do(context.Background(), http.MethodGet, "/", nil, nil))

	suite.ErrorIs(client.Do(context.Background(), http.MethodGet, "/", nil, nil), httpclient.ErrCircuitOpen)

	suite.Len(suite.spans.Ended(), 1, "the first request only")
}

func (suite *httpClientTestSuite) Test_GivenARequestThatFails_WhenSent_ThenTheSpanHasTheKindOfTheErrorOnly() {
	slow := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	slowBody := func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	closed := func(w http.ResponseWriter, _ *http.Request) {}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		ctx     context.Context
		down    bool
		want    string
	}{
		"timeout":             {slow, context.Background(), false, "timeout"},
		"timeout of the body": {slowBody, context.Background(), false, "timeout"},
		"canceled":            {slow, canceled, false, "canceled"},
		"down":                {closed, context.Background(), true, "network"},
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			server := httptest.NewServer(tc.handler)
			defer server.Close()
			if tc.down {
				server.Close()
			}
			client, err := httpclient.New(httpclient.Settings{BaseURL: server.URL, Timeout: 100 * time.Millisecond},
				httpclient.WithTransport(HTTPClient(suite.provider, "billing")))
			suite.Require().NoError(err)

			suite.Error(client.Do(tc.ctx, http.MethodGet, "/", nil, &struct{}{}))

			suite.Require().Len(suite.spans.Ended(), 1)
			span := suite.spans.Ended()[0]
			suite.Equal(codes.Error, span.Status().Code)
			suite.Empty(span.Status().Description, "the message may quote the URL")
			suite.Equal(tc.want, attr(span, "error.type"))
		})
	}
}

func (suite *httpClientTestSuite) Test_GivenABodyNotReadYet_WhenItIsClosed_ThenTheSpanEnds() {
	client := suite.client(httpclient.Settings{}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("the file"))
	})
	req, err := client.NewRequest(context.Background(), http.MethodGet, "/file", nil)
	suite.Require().NoError(err)

	resp, err := client.Send(req)
	suite.Require().NoError(err)
	suite.Empty(suite.spans.Ended(), "the answer is still to be read")
	suite.Require().NoError(resp.Body.Close())

	suite.Len(suite.spans.Ended(), 1)
	suite.Empty(req.Header.Get("traceparent"), "set on a copy of the request")
}

func (suite *httpClientTestSuite) Test_GivenAProtocolSwitch_WhenSent_ThenTheConnectionCanStillBeWritten() {
	client := suite.client(httpclient.Settings{}, func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
			_ = conn.Close()
		}
	})
	req, err := client.NewRequest(context.Background(), http.MethodGet, "/", nil)
	suite.Require().NoError(err)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "echo")

	resp, err := client.HTTPClient().Do(req)

	suite.Require().NoError(err)
	defer resp.Body.Close()
	suite.Implements((*io.Writer)(nil), resp.Body)
	suite.Len(suite.spans.Ended(), 1)
}

func (suite *httpClientTestSuite) Test_GivenTracingOff_WhenSent_ThenTheTraceOfTheCallerGoesOn() {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("traceparent") }))
	defer server.Close()
	var off *Provider
	client, err := httpclient.New(httpclient.Settings{BaseURL: server.URL}, httpclient.WithTransport(HTTPClient(off, "billing")))
	suite.Require().NoError(err)
	ctx, caller := suite.provider.Tracer("test").Start(context.Background(), "request")

	suite.Require().NoError(client.Do(ctx, http.MethodGet, "/", nil, nil))

	suite.Contains(got, caller.SpanContext().SpanID().String())
}
