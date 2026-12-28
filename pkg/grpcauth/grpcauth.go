// Package grpcauth authenticates the calls of a gRPC server by a Bearer token
// in the "authorization" metadata, with a policy that each service declares:
// which of its methods require the token and which are public.
//
// Every service registered on the server must declare its policy: Verify
// fails when one does not, so a service cannot be left open by forgetting
// it. Declare the policies next to the registrations, and verify them before
// serving:
//
//	policy := grpcauth.NewPolicy()
//	server := grpc.NewServer(
//		grpc.ChainUnaryInterceptor(grpcauth.UnaryServerInterceptor(policy, authenticate)),
//		grpc.ChainStreamInterceptor(grpcauth.StreamServerInterceptor(policy, authenticate)),
//	)
//
//	healthpb.RegisterHealthServer(server, health.NewServer())
//	policy.Service(healthpb.Health_ServiceDesc.ServiceName, grpcauth.Public)
//
//	userspb.RegisterUsersServer(server, users)
//	policy.Service(userspb.Users_ServiceDesc.ServiceName, grpcauth.Required.Except("GetPublicProfile"))
//
//	if err := policy.Verify(server); err != nil {
//		return err
//	}
//
// The Authenticator validates the token and returns the context the handler
// runs with, holding the authenticated identity.
package grpcauth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// MetadataKey is the metadata key of the token: "authorization", with the
// value "Bearer <token>".
const MetadataKey = "authorization"

// Authenticator validates the token of a call and returns ctx with the
// authenticated identity, for the handler. It is called only for the methods
// that require authentication.
//
// Its error must be a gRPC status, such as codes.Unauthenticated for an
// invalid token or codes.PermissionDenied for a blocked account; it reaches
// the client as is. Any other error, such as the database being down, reaches
// the client as an Internal error that hides its cause: log the cause in the
// Authenticator.
type Authenticator func(ctx context.Context, token string) (context.Context, error)

// Rule says which methods of a service require authentication: all of them
// (Required) or none (Public), except the ones named with Except.
type Rule struct {
	public bool
	except map[string]bool
}

var (
	// Required: every method of the service requires a valid token.
	Required = Rule{}
	// Public: no method of the service requires a token.
	Public = Rule{public: true}
)

// Except returns the rule with the opposite one for the named methods (the
// method names of the .proto, such as "GetUser"): Required.Except("Login")
// lets Login through without a token, Public.Except("Delete") requires one
// for Delete.
func (r Rule) Except(methods ...string) Rule {
	except := maps.Clone(r.except)
	if except == nil {
		except = make(map[string]bool, len(methods))
	}
	for _, method := range methods {
		except[method] = true
	}
	return Rule{public: r.public, except: except}
}

// requires reports whether the rule requires authentication for method.
func (r Rule) requires(method string) bool {
	return r.public == r.except[method]
}

// Policy holds the Rule of each service. Declare the rules before the server
// serves; the interceptors read them during the calls.
type Policy struct {
	mu       sync.RWMutex
	services map[string]Rule
	// errs are the declaration mistakes, reported by Verify.
	errs []error
}

// NewPolicy returns a policy with no service declared.
func NewPolicy() *Policy {
	return &Policy{services: make(map[string]Rule)}
}

// Service declares the rule of the service with the full name name (the
// package of the .proto and the service, such as "users.v1.Users"; use the
// ServiceName of the ServiceDesc protoc generates). Declaring a service twice
// is a mistake that Verify reports.
func (p *Policy) Service(name string, rule Rule) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if name == "" {
		p.errs = append(p.errs, errors.New("auth policy declared for a service with no name"))
		return
	}
	if _, ok := p.services[name]; ok {
		p.errs = append(p.errs, fmt.Errorf("auth policy of service %q declared twice", name))
		return
	}
	p.services[name] = rule
}

// Requires reports whether the method, in the form of
// grpc.UnaryServerInfo.FullMethod ("/users.v1.Users/GetUser"), requires
// authentication. A method of a service with no rule requires it: the policy
// fails closed.
func (p *Policy) Requires(fullMethod string) bool {
	service, method, ok := strings.Cut(strings.TrimPrefix(fullMethod, "/"), "/")
	if !ok {
		return true
	}

	p.mu.RLock()
	rule, declared := p.services[service]
	p.mu.RUnlock()

	return !declared || rule.requires(method)
}

// ServiceInfoProvider is what Verify reads the services from: a
// *grpc.Server.
type ServiceInfoProvider interface {
	GetServiceInfo() map[string]grpc.ServiceInfo
}

// Verify checks the policy against the services registered on server: each
// one must have a rule, each rule must be of a registered service, and each
// method named in Except must exist. It also reports a service declared twice.
// Call it after registering the services, before serving: an error means a
// mistake in the code, so the app should not start.
func (p *Policy) Verify(server ServiceInfoProvider) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	errs := slices.Clone(p.errs)
	registered := server.GetServiceInfo()

	for _, name := range slices.Sorted(maps.Keys(registered)) {
		if _, ok := p.services[name]; !ok {
			errs = append(errs, fmt.Errorf("service %q has no auth policy: declare it with Policy.Service", name))
		}
	}

	for _, name := range slices.Sorted(maps.Keys(p.services)) {
		info, ok := registered[name]
		if !ok {
			errs = append(errs, fmt.Errorf("auth policy of service %q, which is not registered", name))
			continue
		}
		for _, method := range slices.Sorted(maps.Keys(p.services[name].except)) {
			if !slices.ContainsFunc(info.Methods, func(m grpc.MethodInfo) bool { return m.Name == method }) {
				errs = append(errs, fmt.Errorf("auth policy of service %q names the method %q, which the service does not have", name, method))
			}
		}
	}

	return errors.Join(errs...)
}

// UnaryServerInterceptor returns the interceptor that authenticates the unary
// calls whose method requires it, with authenticate, and runs the handler
// with the context it returns. A call without a valid Bearer token fails with
// codes.Unauthenticated.
func UnaryServerInterceptor(p *Policy, authenticate Authenticator) grpc.UnaryServerInterceptor {
	mustBeSet(p, authenticate)
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx, err := p.authenticate(ctx, info.FullMethod, authenticate)
		if err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// StreamServerInterceptor returns the interceptor that authenticates the
// streams whose method requires it, as UnaryServerInterceptor does; the
// handler gets the context authenticate returns from the stream's Context.
func StreamServerInterceptor(p *Policy, authenticate Authenticator) grpc.StreamServerInterceptor {
	mustBeSet(p, authenticate)
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx, err := p.authenticate(ss.Context(), info.FullMethod, authenticate)
		if err != nil {
			return err
		}
		return handler(srv, &authenticatedStream{ServerStream: ss, ctx: ctx})
	}
}

func mustBeSet(p *Policy, authenticate Authenticator) {
	if p == nil {
		panic("grpcauth: nil policy")
	}
	if authenticate == nil {
		panic("grpcauth: nil authenticator")
	}
}

// authenticate returns ctx unchanged for a public method, and the context
// authenticate returns otherwise.
func (p *Policy) authenticate(ctx context.Context, fullMethod string, authenticate Authenticator) (context.Context, error) {
	if !p.Requires(fullMethod) {
		return ctx, nil
	}

	token, err := BearerToken(ctx)
	if err != nil {
		return nil, err
	}

	authCtx, err := authenticate(ctx, token)
	if err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, status.Error(codes.Internal, "internal server error")
	}
	if authCtx == nil {
		return ctx, nil
	}
	return authCtx, nil
}

// BearerToken returns the token of the "authorization: Bearer <token>"
// metadata of the incoming call, or a codes.Unauthenticated error when there
// is none, more than one, or it is not in that format.
func BearerToken(ctx context.Context) (string, error) {
	values := metadata.ValueFromIncomingContext(ctx, MetadataKey)
	if len(values) == 0 {
		return "", status.Error(codes.Unauthenticated, "authorization metadata is required")
	}
	if len(values) > 1 {
		return "", status.Error(codes.Unauthenticated, "only one authorization metadata is allowed")
	}

	scheme, token, _ := strings.Cut(values[0], " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", status.Error(codes.Unauthenticated, "invalid authorization metadata format")
	}
	return token, nil
}

// authenticatedStream is a stream whose Context is the authenticated one.
type authenticatedStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *authenticatedStream) Context() context.Context {
	return s.ctx
}
