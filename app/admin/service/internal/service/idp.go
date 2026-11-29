package service

import (
	"context"
	"fmt"
	"strings"

	adminidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/idp/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	"github.com/Servora-Kit/plateau/security/audit"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

const identityProviderResourceType = "iam.plateau.dev/IdentityProvider"

var (
	_ adminidpv1.IdentityProviderServiceServer     = (*IdentityProviderService)(nil)
	_ adminidpv1.IdentityProviderServiceHTTPServer = (*IdentityProviderService)(nil)
)

// IdentityProviderService implements plateau.admin.idp.v1.IdentityProviderServiceServer and HTTP handlers.
type IdentityProviderService struct {
	adminidpv1.UnimplementedIdentityProviderServiceServer
	uc *biz.IdentityProviderUsecase
}

// NewIdentityProviderService constructs IdentityProviderService with canonical resource validation and domain error mapping.
func NewIdentityProviderService(uc *biz.IdentityProviderUsecase) (*IdentityProviderService, error) {
	if uc == nil {
		return nil, fmt.Errorf("admin identity provider service: usecase is nil")
	}
	return &IdentityProviderService{uc: uc}, nil
}

func (s *IdentityProviderService) ListIdentityProviders(ctx context.Context, req *adminidpv1.ListIdentityProvidersRequest) (*adminidpv1.ListIdentityProvidersResponse, error) {
	resp, err := s.uc.ListIdentityProviders(ctx, req)
	if err != nil {
		return nil, identityProviderError(ctx, err)
	}
	return resp, nil
}

func (s *IdentityProviderService) GetIdentityProvider(ctx context.Context, req *adminidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	name, err := iamidpv1.ParseIdentityProviderName(req.GetName())
	if err != nil {
		return nil, err
	}
	idp, err := s.uc.GetIdentityProvider(ctx, name)
	if err != nil {
		return nil, identityProviderError(ctx, err)
	}
	return idp, nil
}

func (s *IdentityProviderService) CreateIdentityProvider(ctx context.Context, req *adminidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	audit.SetResource(ctx, identityProviderResourceType, "")
	if req.GetIdentityProvider() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "identity_provider is required")
	}
	if candidateID := strings.TrimSpace(req.GetIdentityProviderId()); candidateID != "" {
		if candidateName, err := iamidpv1.NewIdentityProviderName(candidateID).Format(); err == nil {
			audit.SetResource(ctx, identityProviderResourceType, candidateName)
		}
	}
	created, err := s.uc.CreateIdentityProvider(ctx, req)
	if err != nil {
		return nil, identityProviderError(ctx, err)
	}
	if createdName := created.GetName(); createdName != "" {
		audit.SetResource(ctx, identityProviderResourceType, createdName)
	}
	return created, nil
}

func (s *IdentityProviderService) UpdateIdentityProvider(ctx context.Context, req *adminidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	audit.SetResource(ctx, identityProviderResourceType, "")
	if req.GetIdentityProvider() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "identity_provider is required")
	}
	name, err := parseAndAuditIdentityProviderName(ctx, req.GetIdentityProvider().GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateIdentityProvider(ctx, name, req.GetIdentityProvider(), req.GetUpdateMask())
	if err != nil {
		return nil, identityProviderError(ctx, err)
	}
	return updated, nil
}

func (s *IdentityProviderService) DisableIdentityProvider(ctx context.Context, req *adminidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	name, err := parseAndAuditIdentityProviderName(ctx, req.GetName())
	if err != nil {
		return nil, err
	}
	disabled, err := s.uc.DisableIdentityProvider(ctx, name, req.GetEtag())
	if err != nil {
		return nil, identityProviderError(ctx, err)
	}
	return disabled, nil
}

func (s *IdentityProviderService) EnableIdentityProvider(ctx context.Context, req *adminidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	name, err := parseAndAuditIdentityProviderName(ctx, req.GetName())
	if err != nil {
		return nil, err
	}
	enabled, err := s.uc.EnableIdentityProvider(ctx, name, req.GetEtag())
	if err != nil {
		return nil, identityProviderError(ctx, err)
	}
	return enabled, nil
}

func (s *IdentityProviderService) DeleteIdentityProvider(ctx context.Context, req *adminidpv1.DeleteIdentityProviderRequest) (*emptypb.Empty, error) {
	name, err := parseAndAuditIdentityProviderName(ctx, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteIdentityProvider(ctx, name, req.GetEtag()); err != nil {
		return nil, identityProviderError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func parseAndAuditIdentityProviderName(ctx context.Context, raw string) (iamidpv1.IdentityProviderName, error) {
	name, err := iamidpv1.ParseIdentityProviderName(raw)
	if err != nil {
		return iamidpv1.IdentityProviderName{}, err
	}
	audit.SetResource(ctx, identityProviderResourceType, "identityProviders/"+name.IdentityProvider)
	return name, nil
}

func identityProviderError(ctx context.Context, err error) error {
	if pre := commonPrecheckError(ctx, err); pre != nil {
		return pre
	}
	se := kerrors.FromError(err)

	switch {
	case iamidpv1.IsIdentityProviderErrorReasonNotFound(err):
		return adminidpv1.ErrorAdminIdentityProviderErrorReasonNotFound("identity provider not found").WithCause(err)
	case iamidpv1.IsIdentityProviderErrorReasonAlreadyExists(err):
		return adminidpv1.ErrorAdminIdentityProviderErrorReasonAlreadyExists("identity provider already exists").WithCause(err)
	case iamidpv1.IsIdentityProviderErrorReasonInvalidConfig(err):
		return adminidpv1.ErrorAdminIdentityProviderErrorReasonInvalidConfig("%s", downstreamMessage(se, "invalid identity provider configuration")).WithCause(err)
	case iamidpv1.IsIdentityProviderErrorReasonInvalidState(err):
		return adminidpv1.ErrorAdminIdentityProviderErrorReasonInvalidState("identity provider state does not allow this operation").WithCause(err)
	case iamidpv1.IsIdentityProviderErrorReasonEtagMismatch(err):
		return adminidpv1.ErrorAdminIdentityProviderErrorReasonEtagMismatch("identity provider etag does not match").WithCause(err)
	}
	if badReq := commonBadRequestError(se, err); badReq != nil {
		return badReq
	}
	return adminidpv1.ErrorAdminIdentityProviderErrorReasonDownstreamUnavailable("downstream identity service is temporarily unavailable").WithCause(err)
}
