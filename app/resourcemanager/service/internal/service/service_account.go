package service

import (
	"context"
	"errors"
	"fmt"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security/audit"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// ServiceAccountService adapts plateau.resourcemanager.v1.ServiceAccountServiceServer to biz.ServiceAccountUsecase.
type ServiceAccountService struct {
	resourcemanagerv1.UnimplementedServiceAccountServiceServer
	uc      *biz.ServiceAccountUsecase
	saPlan  *corecrud.ResourcePlan[*resourcemanagerv1.ServiceAccount]
	keyPlan *corecrud.ResourcePlan[*resourcemanagerv1.ServiceAccountKey]
}

// NewServiceAccountService constructs ServiceAccountService.
func NewServiceAccountService(uc *biz.ServiceAccountUsecase) (*ServiceAccountService, error) {
	if uc == nil {
		return nil, fmt.Errorf("resourcemanager service account service: usecase is nil")
	}
	return &ServiceAccountService{
		uc:      uc,
		saPlan:  corecrud.MustBuildResourcePlan[*resourcemanagerv1.ServiceAccount](resourcemanagerv1.ServiceAccountCRUDDescriptor()),
		keyPlan: corecrud.MustBuildResourcePlan[*resourcemanagerv1.ServiceAccountKey](resourcemanagerv1.ServiceAccountKeyCRUDDescriptor()),
	}, nil
}

func (s *ServiceAccountService) CreateServiceAccount(ctx context.Context, req *resourcemanagerv1.CreateServiceAccountRequest) (*resourcemanagerv1.ServiceAccount, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetServiceAccount() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "service_account is required")
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	prepared, err := s.saPlan.PrepareCreate(req.GetServiceAccount())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateServiceAccount(ctx, actor, projName, req.GetServiceAccountId(), prepared)
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return s.saPlan.ToResponse(created)
}

func (s *ServiceAccountService) GetServiceAccount(ctx context.Context, req *resourcemanagerv1.GetServiceAccountRequest) (*resourcemanagerv1.ServiceAccount, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseServiceAccountName(req.GetName())
	if err != nil {
		return nil, err
	}
	sa, err := s.uc.GetServiceAccount(ctx, actor, name)
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return s.saPlan.ToResponse(sa)
}

func (s *ServiceAccountService) ListServiceAccounts(ctx context.Context, req *resourcemanagerv1.ListServiceAccountsRequest) (*resourcemanagerv1.ListServiceAccountsResponse, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.saPlan.PrepareList(corecrud.ListInput{
		Collection:   projName.MustFormat() + "/serviceAccounts",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListServiceAccounts(ctx, actor, projName, query)
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	items, err := s.saPlan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &resourcemanagerv1.ListServiceAccountsResponse{
		ServiceAccounts: items,
		NextPageToken:   result.NextPageToken(),
		TotalSize:       result.TotalSizePtr(),
	}, nil
}

func (s *ServiceAccountService) UpdateServiceAccount(ctx context.Context, req *resourcemanagerv1.UpdateServiceAccountRequest) (*resourcemanagerv1.ServiceAccount, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetServiceAccount() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "service_account is required")
	}
	name, err := resourcemanagerv1.ParseServiceAccountName(req.GetServiceAccount().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.saPlan.PrepareUpdate(req.GetServiceAccount(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateServiceAccount(ctx, actor, name, prepared)
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return s.saPlan.ToResponse(updated)
}

func (s *ServiceAccountService) DisableServiceAccount(ctx context.Context, req *resourcemanagerv1.DisableServiceAccountRequest) (*resourcemanagerv1.ServiceAccount, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseServiceAccountName(req.GetName())
	if err != nil {
		return nil, err
	}
	disabled, err := s.uc.DisableServiceAccount(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return s.saPlan.ToResponse(disabled)
}

func (s *ServiceAccountService) EnableServiceAccount(ctx context.Context, req *resourcemanagerv1.EnableServiceAccountRequest) (*resourcemanagerv1.ServiceAccount, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseServiceAccountName(req.GetName())
	if err != nil {
		return nil, err
	}
	enabled, err := s.uc.EnableServiceAccount(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return s.saPlan.ToResponse(enabled)
}

func (s *ServiceAccountService) DeleteServiceAccount(ctx context.Context, req *resourcemanagerv1.DeleteServiceAccountRequest) (*emptypb.Empty, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseServiceAccountName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteServiceAccount(ctx, actor, name, req.GetEtag()); err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *ServiceAccountService) GetServiceAccountKey(ctx context.Context, req *resourcemanagerv1.GetServiceAccountKeyRequest) (*resourcemanagerv1.ServiceAccountKey, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseServiceAccountKeyName(req.GetName())
	if err != nil {
		return nil, err
	}
	key, err := s.uc.GetServiceAccountKey(ctx, actor, name)
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return s.keyPlan.ToResponse(key)
}

func (s *ServiceAccountService) ListServiceAccountKeys(ctx context.Context, req *resourcemanagerv1.ListServiceAccountKeysRequest) (*resourcemanagerv1.ListServiceAccountKeysResponse, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	saName, err := resourcemanagerv1.ParseServiceAccountName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.keyPlan.PrepareList(corecrud.ListInput{
		Collection: saName.MustFormat() + "/keys",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListServiceAccountKeys(ctx, actor, saName, query)
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	items, err := s.keyPlan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &resourcemanagerv1.ListServiceAccountKeysResponse{
		Keys:          items,
		NextPageToken: result.NextPageToken(),
	}, nil
}

func (s *ServiceAccountService) IssueServiceAccountKey(ctx context.Context, req *resourcemanagerv1.IssueServiceAccountKeyRequest) (*resourcemanagerv1.IssueServiceAccountKeyResponse, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	saName, err := resourcemanagerv1.ParseServiceAccountName(req.GetParent())
	if err != nil {
		return nil, err
	}
	key, secret, err := s.uc.IssueServiceAccountKey(ctx, actor, saName, req.GetDisplayName(), req.GetExpiresTime())
	if err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	sanitizedKey, err := s.keyPlan.ToResponse(key)
	if err != nil {
		return nil, err
	}
	if keyName := sanitizedKey.GetName(); keyName != "" {
		audit.SetResource(ctx, resourcemanagerv1.ServiceAccountKeyResourceType, keyName)
	}
	return &resourcemanagerv1.IssueServiceAccountKeyResponse{
		Key:          sanitizedKey,
		ClientSecret: secret,
	}, nil
}

func (s *ServiceAccountService) DeleteServiceAccountKey(ctx context.Context, req *resourcemanagerv1.DeleteServiceAccountKeyRequest) (*emptypb.Empty, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseServiceAccountKeyName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteServiceAccountKey(ctx, actor, name); err != nil {
		return nil, serviceAccountError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func serviceAccountError(ctx context.Context, err error) error {
	return mapDomainError(ctx, err, func(err error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound), errors.Is(err, biz.ErrServiceAccountNotFound):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonNotFound("service account not found")
		case errors.Is(err, biz.ErrProjectNotFound):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonProjectNotFound("parent project not found")
		case errors.Is(err, biz.ErrKeyNotFound):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonKeyNotFound("service account key not found")
		case errors.Is(err, biz.ErrAlreadyExists):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonAlreadyExists("service account already exists in project")
		case errors.Is(err, biz.ErrOrganizationFrozen):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonOrganizationFrozen("parent organization is frozen")
		case errors.Is(err, biz.ErrProjectDeleted):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonProjectDeleted("parent project is deleted")
		case errors.Is(err, biz.ErrEtagMismatch):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonEtagMismatch("service account etag mismatch")
		case errors.Is(err, biz.ErrKeyLimitExceeded):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonKeyLimitExceeded("service account key limit exceeded")
		case errors.Is(err, biz.ErrInvalidKeyExpiration):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonInvalidKeyExpiration("service account key expiration time must be a valid future timestamp")
		case errors.Is(err, biz.ErrDownstreamUnavailable):
			return resourcemanagerv1.ErrorServiceAccountErrorReasonDownstreamUnavailable("downstream service temporarily unavailable")
		default:
			return nil
		}
	})
}
