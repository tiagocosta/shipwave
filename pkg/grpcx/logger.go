package grpcx

import (
	"context"
	"log/slog"
	"net"
	"time"

	"github.com/tiagocosta/shipwave/pkg/logx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// LoggerUnary returns the interceptor that logs one record per unary call,
// "grpc request", at info: method, code (OK, NotFound...), duration_ms and ip
// (the peer's). which says which calls: all of them, or only those that
// failed on the server's side (Unknown, Internal, Unavailable, DataLoss,
// DeadlineExceeded, Unimplemented) and the slow ones (logx.FailedRequests),
// or none. It is the gRPC version of httpmw.Logger: chain it after
// RequestIDUnary, so the record has the request id, and before
// RecoveryUnary, so it logs the Internal of a panic.
func LoggerUnary(log *slog.Logger, which logx.Requests) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		began := time.Now()
		resp, err := handler(ctx, req)
		logCall(ctx, log, which, info.FullMethod, err, began)
		return resp, err
	}
}

// LoggerStream returns the interceptor that logs one record per stream, when
// it ends, as LoggerUnary does for the unary calls.
func LoggerStream(log *slog.Logger, which logx.Requests) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		began := time.Now()
		err := handler(srv, ss)
		logCall(ss.Context(), log, which, info.FullMethod, err, began)
		return err
	}
}

// logCall logs the call of method that ended with err, when which takes it.
func logCall(ctx context.Context, log *slog.Logger, which logx.Requests, method string, err error, began time.Time) {
	code, took := status.Code(err), time.Since(began)
	if !which.Logs(serverFailure(code), took) {
		return
	}
	log.LogAttrs(ctx, slog.LevelInfo, "grpc request",
		slog.String("method", method),
		slog.String("code", code.String()),
		slog.Float64("duration_ms", float64(took.Microseconds())/1000),
		slog.String("ip", peerIP(ctx)),
	)
}

// serverFailure reports whether code is a failure on the server's side, the
// codes that HTTP answers with a status of 500 or more.
func serverFailure(code codes.Code) bool {
	switch code {
	case codes.Unknown, codes.Internal, codes.Unavailable, codes.DataLoss, codes.DeadlineExceeded, codes.Unimplemented:
		return true
	}
	return false
}

// peerIP is the IP of the client of the call, or "" when unknown.
func peerIP(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return ""
	}
	if host, _, err := net.SplitHostPort(p.Addr.String()); err == nil {
		return host
	}
	return p.Addr.String()
}
