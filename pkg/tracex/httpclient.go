package tracex

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/tiagocosta/shipwave/pkg/internal/httperr"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// HTTPClient returns the wrapper of a transport that makes a span of each
// request to the service called name, a child of the span of the request's
// context, for httpclient.WithTransport:
//
//	httpclient.New(settings, httpclient.WithTransport(tracex.HTTPClient(provider, "billing")))
//
// There each attempt of a retried request is a span, and a request the open
// circuit stops, which is not sent, has none. The span is named after the
// method and the service ("GET billing"), as the path may have an id, and
// ends when the body of the answer is read or closed. An answer from 400 up
// marks it as an error, and so does a failure, with its kind (error.type) but
// not its message. It has the URL without the query, which may hold a secret.
//
// The trace goes on in the traceparent header, so the service continues it.
// The baggage does not: it may carry what the app's own caller sent, and the
// service is often someone else's.
func HTTPClient(provider trace.TracerProvider, name string) func(http.RoundTripper) http.RoundTripper {
	return func(next http.RoundTripper) http.RoundTripper {
		return &clientTransport{next: next, tracer: tracer(provider), name: name}
	}
}

type clientTransport struct {
	next   http.RoundTripper
	tracer trace.Tracer
	name   string
}

func (t *clientTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, span := t.tracer.Start(req.Context(), req.Method+" "+t.name,
		trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(t.attributes(req)...))

	req = req.Clone(ctx) // a RoundTripper must not change the request it gets
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(req.Header))

	resp, err := t.next.RoundTrip(req)
	if err != nil {
		failSpan(ctx, span, err)
		span.End()
		return resp, err
	}
	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode >= 400 {
		span.SetAttributes(attribute.String("error.type", strconv.Itoa(resp.StatusCode)))
		span.SetStatus(codes.Error, "")
	}
	if resp.Body == nil || resp.StatusCode == http.StatusSwitchingProtocols {
		// the body of a 101 is the connection, also written to: it stays as it is
		span.End()
		return resp, nil
	}
	resp.Body = &tracedBody{ReadCloser: resp.Body, ctx: ctx, span: span}
	return resp, nil
}

func (t *clientTransport) attributes(req *http.Request) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String("http.request.method", req.Method),
		attribute.String("service.peer.name", t.name),
		attribute.String("server.address", req.URL.Hostname()),
		attribute.String("url.full", withoutSecrets(req.URL)),
	}
	if port, err := strconv.Atoi(req.URL.Port()); err == nil {
		attrs = append(attrs, attribute.Int("server.port", port))
	}
	return attrs
}

// withoutSecrets returns u without its query, fragment and user.
func withoutSecrets(u *url.URL) string {
	c := *u
	c.RawQuery, c.ForceQuery, c.Fragment, c.RawFragment, c.User = "", false, "", "", nil
	return c.String()
}

// tracedBody ends the span of the request once the answer is read, or closed.
type tracedBody struct {
	io.ReadCloser
	ctx  context.Context // the request's
	span trace.Span
}

func (b *tracedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	switch {
	case err == io.EOF:
		b.span.End()
	case err != nil:
		failSpan(b.ctx, b.span, err)
	}
	return n, err
}

func (b *tracedBody) Close() error {
	defer b.span.End()
	return b.ReadCloser.Close()
}

// failSpan marks span, of a request of ctx, as failed by err: by its kind, as
// the message may quote the URL.
func failSpan(ctx context.Context, span trace.Span, err error) {
	span.SetAttributes(attribute.String("error.type", httperr.Kind(ctx, err)))
	span.SetStatus(codes.Error, "")
}
