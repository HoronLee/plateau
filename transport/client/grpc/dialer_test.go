package grpc_test

import (
	"testing"

	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	platgrpc "github.com/Servora-Kit/plateau/transport/client/grpc"
	gogrpc "google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

func TestDialClient_NilDialerRejected(t *testing.T) {
	_, err := platgrpc.DialClient(nil, "identity.service", func(cc gogrpc.ClientConnInterface) gogrpc.ClientConnInterface {
		return cc
	})
	if err == nil {
		t.Fatal("DialClient(nil) succeeded, want error")
	}
}

func TestNewServiceDialer_ValidatesOIDCConfig(t *testing.T) {
	if _, _, err := platgrpc.NewServiceDialer("test/client/grpc", nil, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("NewServiceDialer(nil oidc) succeeded, want error")
	}

	dialer, cleanup, err := platgrpc.NewServiceDialer(
		"test/client/grpc",
		nil,
		nil,
		nil,
		&oidcpb.OIDCClient{
			Issuer:       proto.String("https://id.plateau.localhost"),
			ClientId:     proto.String("resourcemanager"),
			ClientSecret: proto.String("dev-secret-32-bytes-minimum-len!"),
		},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("NewServiceDialer() error = %v", err)
	}
	defer cleanup()
	if dialer == nil {
		t.Fatal("NewServiceDialer() returned nil dialer")
	}
}
