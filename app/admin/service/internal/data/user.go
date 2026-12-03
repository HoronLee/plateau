package data

import (
	"context"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
)

const identityServiceName = "identity.service"

type identityUserRepo struct {
	client identityv1.UserServiceClient
}

// NewIdentityUserRepo dials identity.service via Servora's shared gRPC Dialer.
func NewIdentityUserRepo(data *Data) (biz.IdentityUserRepo, error) {
	conn, err := data.grpcDialer.Dial(context.Background(), identityServiceName)
	if err != nil {
		return nil, err
	}
	return &identityUserRepo{client: identityv1.NewUserServiceClient(conn)}, nil
}

func (r *identityUserRepo) ListUsers(ctx context.Context, req *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
	return r.client.ListUsers(ctx, req)
}

func (r *identityUserRepo) GetUser(ctx context.Context, req *identityv1.GetUserRequest) (*identityv1.User, error) {
	return r.client.GetUser(ctx, req)
}

func (r *identityUserRepo) CreateUser(ctx context.Context, req *identityv1.CreateUserRequest) (*identityv1.User, error) {
	return r.client.CreateUser(ctx, req)
}

func (r *identityUserRepo) SendUserVerificationEmail(ctx context.Context, req *identityv1.SendUserVerificationEmailRequest) error {
	_, err := r.client.SendUserVerificationEmail(ctx, req)
	return err
}

func (r *identityUserRepo) UpdateUser(ctx context.Context, req *identityv1.UpdateUserRequest) (*identityv1.User, error) {
	return r.client.UpdateUser(ctx, req)
}

func (r *identityUserRepo) SetUserPassword(ctx context.Context, req *identityv1.SetUserPasswordRequest) error {
	_, err := r.client.SetUserPassword(ctx, req)
	return err
}

func (r *identityUserRepo) RevokeUserSessions(ctx context.Context, req *identityv1.RevokeUserSessionsRequest) error {
	_, err := r.client.RevokeUserSessions(ctx, req)
	return err
}

func (r *identityUserRepo) DisableUser(ctx context.Context, req *identityv1.DisableUserRequest) (*identityv1.User, error) {
	resp, err := r.client.DisableUser(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.GetUser(), nil
}

func (r *identityUserRepo) EnableUser(ctx context.Context, req *identityv1.EnableUserRequest) (*identityv1.User, error) {
	resp, err := r.client.EnableUser(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.GetUser(), nil
}

func (r *identityUserRepo) DeleteUser(ctx context.Context, req *identityv1.DeleteUserRequest) (*identityv1.User, error) {
	return r.client.DeleteUser(ctx, req)
}

func (r *identityUserRepo) UndeleteUser(ctx context.Context, req *identityv1.UndeleteUserRequest) (*identityv1.User, error) {
	return r.client.UndeleteUser(ctx, req)
}

func (r *identityUserRepo) ExpungeUser(ctx context.Context, req *identityv1.ExpungeUserRequest) error {
	_, err := r.client.ExpungeUser(ctx, req)
	return err
}
