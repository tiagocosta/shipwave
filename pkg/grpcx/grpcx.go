// Package grpcx has the pieces of a gRPC server and its clients that are easy
// to get wrong: the TLS and mutual TLS credentials, the interceptors that give
// each call a request id, log it and recover from panics, and a client with a
// default deadline for its calls that sends the request id on.
//
//	creds, err := grpcx.ServerCredentials(certFile, keyFile, caFile)
//	server := grpc.NewServer(
//		grpc.Creds(creds),
//		grpc.ChainUnaryInterceptor(grpcx.RequestIDUnary(), grpcx.LoggerUnary(log, logx.Requests{}), grpcx.RecoveryUnary(log)),
//		grpc.ChainStreamInterceptor(grpcx.RequestIDStream(), grpcx.LoggerStream(log, logx.Requests{}), grpcx.RecoveryStream(log)),
//	)
//
//	conn, err := grpcx.NewClient(grpcx.ClientSettings{
//		Target:     "dns:///billing-service:50051",
//		TLSEnabled: true,
//		Timeout:    10 * time.Second,
//	})
//	billing := billingpb.NewBillingServiceClient(conn)
package grpcx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

// ServerCredentials loads the server certificate, for TLS 1.2 or later. A CA
// file turns on mutual TLS: the clients must present a certificate signed by
// it.
func ServerCredentials(certFile, keyFile, caFile string) (credentials.TransportCredentials, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load certificate: %w", err)
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}

	if caFile != "" {
		pool, err := loadCertPool(caFile)
		if err != nil {
			return nil, err
		}
		tlsCfg.ClientCAs = pool
		tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return credentials.NewTLS(tlsCfg), nil
}

// ClientCredentials returns the TLS credentials of a client, for TLS 1.2 or
// later. The server certificate must be signed by the CA in caFile, or by one
// of the system's CAs when caFile is empty. certFile and keyFile are the
// client certificate, for a server that requires mutual TLS; leave them empty
// otherwise.
func ClientCredentials(caFile, certFile, keyFile string) (credentials.TransportCredentials, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pool, err := loadCertPool(caFile)
		if err != nil {
			return nil, err
		}
		tlsCfg.RootCAs = pool
	}
	if certFile != "" || keyFile != "" {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("load certificate: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	return credentials.NewTLS(tlsCfg), nil
}

// loadCertPool reads the PEM certificates of a CA file.
func loadCertPool(caFile string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("read CA: no certificate found in %s", caFile)
	}
	return pool, nil
}

// RecoveryUnary returns the interceptor that turns a panic in a unary call
// into an Internal error, logged at error level with its stack, so it does not
// end the process: gRPC, unlike net/http, does not recover panics. Chain it
// first, so it also covers the interceptors after it.
func RecoveryUnary(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer recoverPanic(ctx, log, info.FullMethod, &err)
		return handler(ctx, req)
	}
}

// RecoveryStream returns the interceptor that turns a panic in a stream into
// an Internal error, logged at error level with its stack.
func RecoveryStream(log *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		ctx := context.Background()
		if ss != nil {
			ctx = ss.Context()
		}
		defer recoverPanic(ctx, log, info.FullMethod, &err)
		return handler(srv, ss)
	}
}

// recoverPanic logs a recovered panic with its stack, and sets err to an
// Internal error that does not leak the panic to the client.
func recoverPanic(ctx context.Context, log *slog.Logger, method string, err *error) {
	if r := recover(); r != nil {
		log.LogAttrs(ctx, slog.LevelError, "grpc panic",
			slog.String("method", method),
			slog.String("panic", fmt.Sprint(r)),
			slog.String("stack", string(debug.Stack())))
		*err = status.Error(codes.Internal, "internal server error")
	}
}

// DefaultTimeout returns the client interceptor that gives a deadline of d to
// the unary calls made without one, so a call cannot hang forever. A deadline
// already in the context, such as the one of the HTTP request being served,
// is kept; d of zero adds none. Streams are left alone: they are often long
// on purpose.
func DefaultTimeout(d time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if _, ok := ctx.Deadline(); !ok && d > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}
