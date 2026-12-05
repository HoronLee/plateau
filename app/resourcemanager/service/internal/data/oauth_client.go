package data

import (
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	platgrpc "github.com/Servora-Kit/plateau/transport/client/grpc"
	grpcclient "github.com/Servora-Kit/servora/transport/client/grpc"
)

const identityServiceName = "identity.service"

// NewIdentityOAuthClient dials identity.service OAuthClientService via Servora's shared gRPC Dialer.
func NewIdentityOAuthClient(dialer *grpcclient.Dialer) (identityv1.OAuthClientServiceClient, error) {
	return platgrpc.DialClient(dialer, identityServiceName, identityv1.NewOAuthClientServiceClient)
}
