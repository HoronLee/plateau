// Package grpc provides shared outbound service-to-service gRPC dialer and typed client constructors.
package grpc

import (
	"context"
	"fmt"
	"log/slog"

	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	securityoidc "github.com/HoronLee/plateau/security/oidc"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	servoragrpc "github.com/Servora-Kit/servora/transport/client/grpc"
	"github.com/go-kratos/kratos/v3/registry"
	gogrpc "google.golang.org/grpc"
)

// NewServiceDialer constructs Servora's shared gRPC Dialer wired with OAuth2 client_credentials
// token injection, service discovery, and observability under the given logger scope.
func NewServiceDialer(
	scope string,
	clientCfg *clientv1.Client,
	obs *obsv1.Observability,
	mtc *metrics.Metrics,
	oidcCfg *oidcpb.OIDCClient,
	discovery registry.Discovery,
	l *slog.Logger,
) (*servoragrpc.Dialer, func(), error) {
	tokenMW, tokenCleanup, err := securityoidc.NewServiceTokenMiddleware(oidcCfg)
	if err != nil {
		return nil, nil, fmt.Errorf("build service token middleware: %w", err)
	}

	if l == nil {
		l = slog.Default()
	}
	dialer, dialerCleanup, err := servoragrpc.NewDialer(
		servoragrpc.WithConfig(clientCfg),
		servoragrpc.WithDiscovery(discovery),
		servoragrpc.WithObservability(obs, mtc, l.With("scope", scope)),
		servoragrpc.WithoutCircuitBreaker(),
		servoragrpc.WithMiddleware(tokenMW),
	)
	if err != nil {
		tokenCleanup()
		return nil, nil, err
	}
	return dialer, func() {
		dialerCleanup()
		tokenCleanup()
	}, nil
}

// DialClient dials serviceName via dialer and constructs a generated protobuf gRPC client.
func DialClient[T any](
	dialer *servoragrpc.Dialer,
	serviceName string,
	newClient func(gogrpc.ClientConnInterface) T,
) (T, error) {
	var zero T
	if dialer == nil {
		return zero, fmt.Errorf("dial %s: grpc dialer is nil", serviceName)
	}
	conn, err := dialer.Dial(context.Background(), serviceName)
	if err != nil {
		return zero, err
	}
	return newClient(conn), nil
}
