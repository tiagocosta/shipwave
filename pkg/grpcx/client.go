package grpcx

import (
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
)

// The load balancing policies of ClientSettings.
const (
	// LoadBalancingRoundRobin spreads the calls over every address the
	// target resolves to.
	LoadBalancingRoundRobin = "round_robin"
	// LoadBalancingPickFirst uses one address, moving to the next when it
	// fails.
	LoadBalancingPickFirst = "pick_first"
)

// MinClientKeepaliveTime is the shortest keepalive interval the gRPC library
// accepts from a client.
const MinClientKeepaliveTime = 10 * time.Second

// ClientSettings are how a client calls a gRPC service. The zero value of each
// field is a safe default, except Target and TLSEnabled: a client without TLS
// sends its calls in plain text.
type ClientSettings struct {
	// Target is the gRPC target, such as dns:///billing-service:50051. Its
	// host must be in the server certificate when TLS is on.
	Target string
	// TLSEnabled turns TLS on. TLSCAFile is the CA that signs the server
	// certificate (empty: the system's CAs); TLSCertFile and TLSKeyFile are
	// the client certificate, for servers that require mutual TLS.
	TLSEnabled  bool
	TLSCAFile   string
	TLSCertFile string
	TLSKeyFile  string
	// Timeout is the deadline of the unary calls made without one (see
	// DefaultTimeout); 0 adds none.
	Timeout time.Duration
	// MaxRecvMsgSize is the largest answer accepted, in bytes; 0 keeps the
	// gRPC default (4 MB).
	MaxRecvMsgSize int
	// KeepaliveTime is the interval of the keepalive pings; 0 turns them
	// off. It must not be shorter than the server's minimum, or the server
	// closes the connection. KeepaliveTimeout is how long a ping waits for
	// its answer before the connection is closed; 0 keeps the gRPC default.
	KeepaliveTime    time.Duration
	KeepaliveTimeout time.Duration
	// LoadBalancing is LoadBalancingRoundRobin (the default, when empty) or
	// LoadBalancingPickFirst.
	LoadBalancing string
}

// NewClient creates the connection to the service of s. It does not connect
// yet: the connection is opened on the first call, and reopened when it
// drops. The certificates are read now, so a mistake in them fails here.
//
// The calls send the request id of their context (SendRequestIDUnary), and
// the unary ones get the default timeout of s first; the app's options come
// after the ones of s, so its interceptors (grpc.WithChainUnaryInterceptor)
// run after the timeout is set. Close the connection when the app stops.
func NewClient(s ClientSettings, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	lb := s.LoadBalancing
	if lb == "" {
		lb = LoadBalancingRoundRobin
	}
	if lb != LoadBalancingRoundRobin && lb != LoadBalancingPickFirst {
		return nil, fmt.Errorf("load balancing %q: use %s or %s", lb, LoadBalancingRoundRobin, LoadBalancingPickFirst)
	}
	if s.KeepaliveTime != 0 && s.KeepaliveTime < MinClientKeepaliveTime {
		return nil, fmt.Errorf("keepalive time %s: must be 0 (off) or at least %s", s.KeepaliveTime, MinClientKeepaliveTime)
	}

	creds, err := clientCredentials(s)
	if err != nil {
		return nil, err
	}

	options := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultServiceConfig(fmt.Sprintf(`{"loadBalancingConfig": [{%q: {}}]}`, lb)),
		grpc.WithChainUnaryInterceptor(DefaultTimeout(s.Timeout), SendRequestIDUnary()),
		grpc.WithChainStreamInterceptor(SendRequestIDStream()),
	}
	if s.MaxRecvMsgSize > 0 {
		options = append(options, grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(s.MaxRecvMsgSize)))
	}
	if s.KeepaliveTime > 0 {
		options = append(options, grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:    s.KeepaliveTime,
			Timeout: s.KeepaliveTimeout,
		}))
	}

	return grpc.NewClient(s.Target, append(options, opts...)...)
}

// clientCredentials returns plain-text credentials without TLS, and the ones
// of ClientCredentials with it.
func clientCredentials(s ClientSettings) (credentials.TransportCredentials, error) {
	if !s.TLSEnabled {
		if s.TLSCAFile != "" || s.TLSCertFile != "" || s.TLSKeyFile != "" {
			return nil, fmt.Errorf("TLS files set with TLS off: turn TLS on, or remove them")
		}
		return insecure.NewCredentials(), nil
	}
	return ClientCredentials(s.TLSCAFile, s.TLSCertFile, s.TLSKeyFile)
}
