package data

import (
	"fmt"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	platgrpc "github.com/HoronLee/plateau/transport/client/grpc"
)

// NewIdentityOAuthClient dials identity.service OAuthClientService via Servora's shared gRPC Dialer.
func NewIdentityOAuthClient(data *Data) (identityv1.OAuthClientServiceClient, error) {
	if data == nil {
		return nil, fmt.Errorf("admin identity oauth client: data is nil")
	}
	return platgrpc.DialClient(data.grpcDialer, identityServiceName, identityv1.NewOAuthClientServiceClient)
}
