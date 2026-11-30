package service

import (
	"context"
	"errors"
	"fmt"

	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security/audit"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// IdentityProviderService exposes administrator-only external identity provider management over gRPC.
type IdentityProviderService struct {
	iamidpv1.UnimplementedIdentityProviderServiceServer
	usecase      *biz.IdentityProviderUsecase
	plan         *corecrud.ResourcePlan[*iamidpv1.IdentityProvider]
	listPreparer *corecrud.ListPreparer
}

// NewIdentityProviderService constructs the IdentityProvider gRPC service adapter.
func NewIdentityProviderService(usecase *biz.IdentityProviderUsecase) (*IdentityProviderService, error) {
	if usecase == nil {
		return nil, fmt.Errorf("identity provider service: dependency is missing")
	}
	listPreparer, err := corecrud.NewListPreparer()
	if err != nil {
		return nil, fmt.Errorf("create IdentityProvider ListPreparer: %w", err)
	}
	return &IdentityProviderService{
		usecase:      usecase,
		plan:         corecrud.MustBuildResourcePlan[*iamidpv1.IdentityProvider](iamidpv1.IdentityProviderCRUDDescriptor()),
		listPreparer: listPreparer,
	}, nil
}

func (s *IdentityProviderService) CreateIdentityProvider(
	ctx context.Context,
	request *iamidpv1.CreateIdentityProviderRequest,
) (*iamidpv1.IdentityProvider, error) {
	if request.GetIdentityProvider() == nil {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "identity_provider is required")
	}
	prepared, err := s.plan.PrepareCreate(request.GetIdentityProvider())
	if err != nil {
		return nil, err
	}
	created, err := s.usecase.CreateIdentityProvider(ctx, request.GetIdentityProviderId(), prepared)
	if err != nil {
		return nil, idpError(err)
	}
	filtered, err := s.plan.ToResponse(created)
	if err != nil {
		return nil, err
	}
	audit.SetResource(ctx, iamidpv1.IdentityProviderResourceType, filtered.GetName())
	return filtered, nil
}

func (s *IdentityProviderService) GetIdentityProvider(
	ctx context.Context,
	request *iamidpv1.GetIdentityProviderRequest,
) (*iamidpv1.IdentityProvider, error) {
	name, err := iamidpv1.ParseIdentityProviderName(request.GetName())
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.GetIdentityProvider(ctx, name)
	if err != nil {
		return nil, idpError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *IdentityProviderService) ListIdentityProviders(
	ctx context.Context,
	request *iamidpv1.ListIdentityProvidersRequest,
) (*iamidpv1.ListIdentityProvidersResponse, error) {
	query, err := s.listPreparer.PrepareList(s.plan, corecrud.ListInput{
		Collection:   "identityProviders",
		PageSize:     request.GetPageSize(),
		PageToken:    request.GetPageToken(),
		Filter:       request.GetFilter(),
		OrderBy:      request.GetOrderBy(),
		IncludeTotal: request.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.usecase.ListIdentityProviders(ctx, query)
	if err != nil {
		return nil, idpError(err)
	}
	resources, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	var total *int64
	if value, ok := result.TotalSize(); ok {
		total = &value
	}
	return &iamidpv1.ListIdentityProvidersResponse{
		IdentityProviders: resources,
		NextPageToken:     result.NextPageToken(),
		TotalSize:         total,
	}, nil
}

func (s *IdentityProviderService) UpdateIdentityProvider(
	ctx context.Context,
	request *iamidpv1.UpdateIdentityProviderRequest,
) (*iamidpv1.IdentityProvider, error) {
	if request.GetIdentityProvider() == nil {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "identity_provider is required")
	}
	name, err := iamidpv1.ParseIdentityProviderName(request.GetIdentityProvider().GetName())
	if err != nil {
		return nil, err
	}
	audit.SetResource(ctx, iamidpv1.IdentityProviderResourceType, "identityProviders/"+name.IdentityProvider)
	prepared, err := s.plan.PrepareUpdate(
		request.GetIdentityProvider(),
		request.GetUpdateMask(),
		corecrud.UpdateOptions{Etag: request.GetIdentityProvider().GetEtag()},
	)
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.UpdateIdentityProvider(ctx, name, prepared)
	if err != nil {
		return nil, idpError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *IdentityProviderService) DisableIdentityProvider(
	ctx context.Context,
	request *iamidpv1.DisableIdentityProviderRequest,
) (*iamidpv1.IdentityProvider, error) {
	name, err := iamidpv1.ParseIdentityProviderName(request.GetName())
	if err != nil {
		return nil, err
	}
	audit.SetResource(ctx, iamidpv1.IdentityProviderResourceType, "identityProviders/"+name.IdentityProvider)
	resource, err := s.usecase.DisableIdentityProvider(ctx, name, request.GetEtag())
	if err != nil {
		return nil, idpError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *IdentityProviderService) EnableIdentityProvider(
	ctx context.Context,
	request *iamidpv1.EnableIdentityProviderRequest,
) (*iamidpv1.IdentityProvider, error) {
	name, err := iamidpv1.ParseIdentityProviderName(request.GetName())
	if err != nil {
		return nil, err
	}
	audit.SetResource(ctx, iamidpv1.IdentityProviderResourceType, "identityProviders/"+name.IdentityProvider)
	resource, err := s.usecase.EnableIdentityProvider(ctx, name, request.GetEtag())
	if err != nil {
		return nil, idpError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *IdentityProviderService) DeleteIdentityProvider(
	ctx context.Context,
	request *iamidpv1.DeleteIdentityProviderRequest,
) (*emptypb.Empty, error) {
	name, err := iamidpv1.ParseIdentityProviderName(request.GetName())
	if err != nil {
		return nil, err
	}
	audit.SetResource(ctx, iamidpv1.IdentityProviderResourceType, "identityProviders/"+name.IdentityProvider)
	if err := s.usecase.DeleteIdentityProvider(ctx, name, request.GetEtag()); err != nil {
		return nil, idpError(err)
	}
	return &emptypb.Empty{}, nil
}

func idpError(err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return iamidpv1.ErrorIdentityProviderErrorReasonNotFound("identity provider not found").WithCause(err)
	case errors.Is(err, biz.ErrAlreadyExists):
		return iamidpv1.ErrorIdentityProviderErrorReasonAlreadyExists("identity provider already exists").WithCause(err)
	case errors.Is(err, biz.ErrInvalidIdpConfig):
		return iamidpv1.ErrorIdentityProviderErrorReasonInvalidConfig("identity provider configuration is invalid").WithCause(err)
	case errors.Is(err, biz.ErrIdpInvalidState):
		return iamidpv1.ErrorIdentityProviderErrorReasonInvalidState("identity provider lifecycle state is invalid").WithCause(err)
	case errors.Is(err, biz.ErrIdpEtagMismatch):
		return iamidpv1.ErrorIdentityProviderErrorReasonEtagMismatch("identity provider etag does not match").WithCause(err)
	}
	if _, ok := errors.AsType[*kerrors.Error](err); ok {
		return err
	}
	return kerrors.InternalServer("IAM identity provider operation failed", "identity provider operation failed").WithCause(err)
}
