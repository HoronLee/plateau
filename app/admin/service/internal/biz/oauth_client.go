package biz

import (
	"context"
	"fmt"

	adminclientpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/client/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// IdentityOAuthClientRepo abstracts downstream Identity OAuthClientService gRPC operations.
type IdentityOAuthClientRepo interface {
	RegisterOAuthClient(ctx context.Context, req *identityv1.RegisterOAuthClientRequest) (*identityv1.RegisterOAuthClientResponse, error)
	GetOAuthClient(ctx context.Context, req *identityv1.GetOAuthClientRequest) (*identityv1.OAuthClient, error)
	ListOAuthClients(ctx context.Context, req *identityv1.ListOAuthClientsRequest) (*identityv1.ListOAuthClientsResponse, error)
	UpdateOAuthClient(ctx context.Context, req *identityv1.UpdateOAuthClientRequest) (*identityv1.OAuthClient, error)
	DisableOAuthClient(ctx context.Context, req *identityv1.DisableOAuthClientRequest) (*identityv1.OAuthClient, error)
	EnableOAuthClient(ctx context.Context, req *identityv1.EnableOAuthClientRequest) (*identityv1.OAuthClient, error)
	DeleteOAuthClient(ctx context.Context, req *identityv1.DeleteOAuthClientRequest) error
	CreateOAuthClientSecret(ctx context.Context, req *identityv1.CreateOAuthClientSecretRequest) (*identityv1.CreateOAuthClientSecretResponse, error)
	DeleteOAuthClientSecret(ctx context.Context, req *identityv1.DeleteOAuthClientSecretRequest) error
}

// OAuthClientUsecase orchestrates Identity OAuth 2.0 / OIDC client lifecycle and secret rotation for platform administrators.
type OAuthClientUsecase struct {
	repo IdentityOAuthClientRepo
}

// NewOAuthClientUsecase constructs OAuthClientUsecase backed by IdentityOAuthClientRepo.
func NewOAuthClientUsecase(repo IdentityOAuthClientRepo) (*OAuthClientUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("admin oauth client usecase: repo is nil")
	}
	return &OAuthClientUsecase{repo: repo}, nil
}

func (uc *OAuthClientUsecase) ListOAuthClients(ctx context.Context, req *adminclientpb.ListOAuthClientsRequest) (*adminclientpb.ListOAuthClientsResponse, error) {
	resp, err := uc.repo.ListOAuthClients(ctx, &identityv1.ListOAuthClientsRequest{
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	return &adminclientpb.ListOAuthClientsResponse{
		Clients:       resp.GetClients(),
		NextPageToken: resp.GetNextPageToken(),
		TotalSize:     resp.TotalSize,
	}, nil
}

func (uc *OAuthClientUsecase) GetOAuthClient(ctx context.Context, name identityv1.OAuthClientName) (*identityv1.OAuthClient, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	return uc.repo.GetOAuthClient(ctx, &identityv1.GetOAuthClientRequest{Name: formatted})
}

func (uc *OAuthClientUsecase) CreateOAuthClient(ctx context.Context, req *adminclientpb.CreateOAuthClientRequest) (*adminclientpb.CreateOAuthClientResponse, error) {
	resp, err := uc.repo.RegisterOAuthClient(ctx, &identityv1.RegisterOAuthClientRequest{
		OauthClient:       req.GetOauthClient(),
		OauthClientId:     req.GetOauthClientId(),
		InitialSecretName: req.GetInitialSecretName(),
	})
	if err != nil {
		return nil, err
	}
	return &adminclientpb.CreateOAuthClientResponse{
		Client:       resp.GetClient(),
		ClientSecret: resp.GetClientSecret(),
	}, nil
}

func (uc *OAuthClientUsecase) UpdateOAuthClient(ctx context.Context, name identityv1.OAuthClientName, client *identityv1.OAuthClient, mask *fieldmaskpb.FieldMask) (*identityv1.OAuthClient, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	sanitized := proto.CloneOf(client)
	sanitized.Name = formatted

	return uc.repo.UpdateOAuthClient(ctx, &identityv1.UpdateOAuthClientRequest{
		OauthClient: sanitized,
		UpdateMask:  mask,
	})
}

func (uc *OAuthClientUsecase) DisableOAuthClient(ctx context.Context, name identityv1.OAuthClientName, etag string) (*identityv1.OAuthClient, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	return uc.repo.DisableOAuthClient(ctx, &identityv1.DisableOAuthClientRequest{
		Name: formatted,
		Etag: etag,
	})
}

func (uc *OAuthClientUsecase) EnableOAuthClient(ctx context.Context, name identityv1.OAuthClientName, etag string) (*identityv1.OAuthClient, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	return uc.repo.EnableOAuthClient(ctx, &identityv1.EnableOAuthClientRequest{
		Name: formatted,
		Etag: etag,
	})
}

func (uc *OAuthClientUsecase) DeleteOAuthClient(ctx context.Context, name identityv1.OAuthClientName, etag string) error {
	formatted, err := name.Format()
	if err != nil {
		return err
	}
	return uc.repo.DeleteOAuthClient(ctx, &identityv1.DeleteOAuthClientRequest{
		Name: formatted,
		Etag: etag,
	})
}

func (uc *OAuthClientUsecase) CreateOAuthClientSecret(ctx context.Context, name identityv1.OAuthClientName, secretName string, expiresTime *timestamppb.Timestamp) (*adminclientpb.CreateOAuthClientSecretResponse, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	resp, err := uc.repo.CreateOAuthClientSecret(ctx, &identityv1.CreateOAuthClientSecretRequest{
		Name:        formatted,
		SecretName:  secretName,
		ExpiresTime: expiresTime,
	})
	if err != nil {
		return nil, err
	}
	return &adminclientpb.CreateOAuthClientSecretResponse{
		Secret:      resp.GetSecret(),
		SecretValue: resp.GetSecretValue(),
	}, nil
}

func (uc *OAuthClientUsecase) DeleteOAuthClientSecret(ctx context.Context, name identityv1.OAuthClientName, secretID string) error {
	formatted, err := name.Format()
	if err != nil {
		return err
	}
	return uc.repo.DeleteOAuthClientSecret(ctx, &identityv1.DeleteOAuthClientSecretRequest{
		Name:     formatted,
		SecretId: secretID,
	})
}
