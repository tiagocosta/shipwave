package grpcx

import (
	"context"
	"log/slog"

	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// RequestIDUnary returns the interceptor that gives each unary call an id: the
// one of the x-request-id metadata (requestid.MetadataKey), when
// requestid.Parse accepts it, or a new one. The id goes back in the header of
// the response, in the context (requestid.From) and in a new log scope
// (logx.NewScope) as request_id, so every record of the call carries it. It
// is the gRPC version of httpmw.RequestID: chain it first.
func RequestIDUnary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx, id := withRequestID(ctx)
		// the header is sent with the response, or with the error
		_ = grpc.SetHeader(ctx, metadata.Pairs(requestid.MetadataKey, id))
		return handler(ctx, req)
	}
}

// RequestIDStream returns the interceptor that gives each stream an id, as
// RequestIDUnary does for the unary calls.
func RequestIDStream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx, id := withRequestID(ss.Context())
		_ = ss.SetHeader(metadata.Pairs(requestid.MetadataKey, id))
		return handler(srv, &contextStream{ServerStream: ss, ctx: ctx})
	}
}

// withRequestID returns ctx with the request id of its incoming metadata, or
// a new one, and its log scope.
func withRequestID(ctx context.Context) (context.Context, string) {
	var received string
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if values := md.Get(requestid.MetadataKey); len(values) > 0 {
			received = values[0]
		}
	}
	id, ok := requestid.Parse(received)
	if !ok {
		id = requestid.New()
	}
	ctx = requestid.With(ctx, id)
	return logx.NewScope(ctx, slog.String("request_id", id)), id
}

// contextStream is a server stream with another context, the one its handler
// gets.
type contextStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *contextStream) Context() context.Context { return s.ctx }

// SendRequestIDUnary returns the client interceptor that sends the request id
// of the call's context (requestid.From), such as the one of the HTTP request
// or the message being processed, in the x-request-id metadata, so the
// service called logs with the same id. A call without one, or that already
// sets the metadata, is left alone. NewClient chains it.
func SendRequestIDUnary() grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		return invoker(outgoingRequestID(ctx), method, req, reply, cc, opts...)
	}
}

// SendRequestIDStream returns the client interceptor that sends the request
// id in the streams, as SendRequestIDUnary does in the unary calls.
func SendRequestIDStream() grpc.StreamClientInterceptor {
	return func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		return streamer(outgoingRequestID(ctx), desc, cc, method, opts...)
	}
}

// outgoingRequestID returns ctx with the request id in its outgoing metadata.
func outgoingRequestID(ctx context.Context) context.Context {
	id, ok := requestid.From(ctx)
	if !ok {
		return ctx
	}
	if md, ok := metadata.FromOutgoingContext(ctx); ok && len(md.Get(requestid.MetadataKey)) > 0 {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, requestid.MetadataKey, id)
}
