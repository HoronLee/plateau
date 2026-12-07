package data

import (
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	platgrpc "github.com/HoronLee/plateau/transport/client/grpc"
	grpcclient "github.com/Servora-Kit/servora/transport/client/grpc"
)

// NewIdentityUserClient dials identity.service UserService via Servora's shared gRPC Dialer.
func NewIdentityUserClient(dialer *grpcclient.Dialer) (identityv1.UserServiceClient, error) {
	return platgrpc.DialClient(dialer, identityServiceName, identityv1.NewUserServiceClient)
}
