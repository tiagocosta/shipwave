package grpcx

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/internal/testcerts"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

type grpcxTestSuite struct {
	suite.Suite
	certs testcerts.Certs
}

func TestGrpcxTestSuite(t *testing.T) {
	suite.Run(t, new(grpcxTestSuite))
}

func (suite *grpcxTestSuite) SetupTest() {
	suite.certs = testcerts.New(suite.T())
}

// serve starts a server with the standard health service and creds, on a
// free port of 127.0.0.1, until the test ends.
func (suite *grpcxTestSuite) serve(creds credentials.TransportCredentials) string {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	server := grpc.NewServer(grpc.Creds(creds))
	healthpb.RegisterHealthServer(server, health.NewServer())
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)
	return lis.Addr().String()
}

// check calls the health service at addr with creds.
func (suite *grpcxTestSuite) check(addr string, creds credentials.TransportCredentials) error {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	suite.Require().NoError(err)
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	return err
}

func (suite *grpcxTestSuite) serverCreds(caFile string) credentials.TransportCredentials {
	creds, err := ServerCredentials(suite.certs.ServerCert, suite.certs.ServerKey, caFile)
	suite.Require().NoError(err)
	return creds
}

func (suite *grpcxTestSuite) clientCreds(caFile, certFile, keyFile string) credentials.TransportCredentials {
	creds, err := ClientCredentials(caFile, certFile, keyFile)
	suite.Require().NoError(err)
	return creds
}

func (suite *grpcxTestSuite) TestTLS() {
	addr := suite.serve(suite.serverCreds(""))

	suite.NoError(suite.check(addr, suite.clientCreds(suite.certs.CAFile, "", "")))
	suite.Error(suite.check(addr, insecure.NewCredentials()), "a plain-text client is refused")
	suite.Error(suite.check(addr, suite.clientCreds("", "", "")), "the system's CAs do not trust the test CA")
}

func (suite *grpcxTestSuite) TestMutualTLS() {
	addr := suite.serve(suite.serverCreds(suite.certs.CAFile))

	suite.NoError(suite.check(addr, suite.clientCreds(suite.certs.CAFile, suite.certs.ClientCert, suite.certs.ClientKey)))
	suite.Error(suite.check(addr, suite.clientCreds(suite.certs.CAFile, "", "")), "a client without a certificate is refused")
}

func (suite *grpcxTestSuite) TestCredentialsReportTheirFiles() {
	dir := suite.T().TempDir()
	notPEM := filepath.Join(dir, "not.pem")
	suite.Require().NoError(os.WriteFile(notPEM, []byte("not a certificate"), 0o600))
	missing := filepath.Join(dir, "missing.crt")

	for name, tc := range map[string]struct {
		create func() error
		err    string
	}{
		"server without its key": {func() error {
			_, err := ServerCredentials(suite.certs.ServerCert, missing, "")
			return err
		}, "load certificate"},
		"server with a missing CA": {func() error {
			_, err := ServerCredentials(suite.certs.ServerCert, suite.certs.ServerKey, missing)
			return err
		}, "read CA"},
		"server with a CA that is not PEM": {func() error {
			_, err := ServerCredentials(suite.certs.ServerCert, suite.certs.ServerKey, notPEM)
			return err
		}, "read CA: no certificate found in " + notPEM},
		"client with a missing CA": {func() error {
			_, err := ClientCredentials(missing, "", "")
			return err
		}, "read CA"},
		"client with a CA that is not PEM": {func() error {
			_, err := ClientCredentials(notPEM, "", "")
			return err
		}, "read CA: no certificate found in " + notPEM},
		"client certificate without its key": {func() error {
			_, err := ClientCredentials(suite.certs.CAFile, suite.certs.ClientCert, "")
			return err
		}, "load certificate"},
		"client key without its certificate": {func() error {
			_, err := ClientCredentials(suite.certs.CAFile, "", suite.certs.ClientKey)
			return err
		}, "load certificate"},
	} {
		err := tc.create()

		suite.Require().Error(err, name)
		suite.Contains(err.Error(), tc.err, name)
	}
}

func (suite *grpcxTestSuite) TestRecoveryUnary() {
	log, logs := logtest.New()
	intercept := RecoveryUnary(log)
	info := &grpc.UnaryServerInfo{FullMethod: "/shop.Orders/Create"}

	resp, err := intercept(context.Background(), "req", info, func(context.Context, any) (any, error) {
		panic("boom")
	})

	suite.Nil(resp)
	suite.Equal(codes.Internal, status.Code(err))
	suite.Equal("internal server error", status.Convert(err).Message(), "the panic is not sent to the client")
	suite.panicLogged(logs, "/shop.Orders/Create")
}

func (suite *grpcxTestSuite) TestRecoveryUnaryWithoutPanic() {
	log, logs := logtest.New()
	intercept := RecoveryUnary(log)
	wantErr := status.Error(codes.NotFound, "no order")

	resp, err := intercept(context.Background(), "req", &grpc.UnaryServerInfo{}, func(_ context.Context, req any) (any, error) {
		return "resp to " + req.(string), wantErr
	})

	suite.Equal("resp to req", resp)
	suite.Equal(wantErr, err)
	suite.Empty(logs.Records())
}

func (suite *grpcxTestSuite) TestRecoveryStream() {
	log, logs := logtest.New()
	intercept := RecoveryStream(log)
	info := &grpc.StreamServerInfo{FullMethod: "/shop.Orders/Watch"}

	err := intercept(nil, nil, info, func(any, grpc.ServerStream) error { panic("boom") })

	suite.Equal(codes.Internal, status.Code(err))
	suite.Equal("internal server error", status.Convert(err).Message())
	suite.panicLogged(logs, "/shop.Orders/Watch")

	logs.Reset()
	wantErr := status.Error(codes.Canceled, "done")
	suite.Equal(wantErr, intercept(nil, nil, info, func(any, grpc.ServerStream) error { return wantErr }))
	suite.Empty(logs.Records())
}

// panicLogged checks the one record of a recovered panic in method.
func (suite *grpcxTestSuite) panicLogged(logs *logtest.Recorder, method string) {
	records := logs.Records()
	suite.Require().Len(records, 1)
	suite.Equal(slog.LevelError, records[0].Level)
	suite.Equal("grpc panic", records[0].Message)
	suite.Equal(method, records[0].Attrs["method"])
	suite.Equal("boom", records[0].Attrs["panic"])
	suite.Contains(records[0].Attrs["stack"], "runtime/debug.Stack", "with the stack")
	suite.Len(records[0].Attrs, 3)
}

// deadline calls the interceptor with ctx and returns the deadline the call got.
func (suite *grpcxTestSuite) deadline(ctx context.Context, d time.Duration) (time.Time, bool) {
	var deadline time.Time
	var ok bool
	err := DefaultTimeout(d)(ctx, "/shop.Orders/Get", nil, nil, nil,
		func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
			deadline, ok = ctx.Deadline()
			return nil
		})
	suite.Require().NoError(err)
	return deadline, ok
}

func (suite *grpcxTestSuite) TestDefaultTimeout() {
	before := time.Now()

	deadline, ok := suite.deadline(context.Background(), 2*time.Second)

	suite.True(ok)
	suite.WithinRange(deadline, before.Add(2*time.Second), time.Now().Add(2*time.Second))
}

func (suite *grpcxTestSuite) TestDefaultTimeoutKeepsTheDeadlineOfTheContext() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	want, _ := ctx.Deadline()

	deadline, ok := suite.deadline(ctx, 2*time.Second)

	suite.True(ok)
	suite.Equal(want, deadline)
}

func (suite *grpcxTestSuite) TestDefaultTimeoutOfZeroAddsNone() {
	_, ok := suite.deadline(context.Background(), 0)

	suite.False(ok)
}

func (suite *grpcxTestSuite) TestDefaultTimeoutReturnsTheCallError() {
	wantErr := status.Error(codes.Unavailable, "down")

	err := DefaultTimeout(time.Second)(context.Background(), "/m", nil, nil, nil,
		func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error { return wantErr })

	suite.Equal(wantErr, err)
}
