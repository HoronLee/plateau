package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// SiteService adapts plateau.blog.v1.SiteServiceServer to biz.SiteUsecase.
type SiteService struct {
	blogv1.UnimplementedSiteServiceServer
	uc   *biz.SiteUsecase
	plan *corecrud.ResourcePlan[*blogv1.Site]
}

// NewSiteService constructs SiteService.
func NewSiteService(uc *biz.SiteUsecase) (*SiteService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog site service: usecase is nil")
	}
	return &SiteService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Site](blogv1.SiteCRUDDescriptor()),
	}, nil
}

func (s *SiteService) resolveSiteName(raw string) (blogv1.SiteName, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return blogv1.NewSiteName(s.uc.DefaultSiteID()), nil
	}
	return blogv1.ParseSiteName(trimmed)
}

func (s *SiteService) GetSite(ctx context.Context, req *blogv1.GetSiteRequest) (*blogv1.Site, error) {
	name, err := s.resolveSiteName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetSite(ctx, name)
	if err != nil {
		return nil, siteError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *SiteService) UpdateSite(ctx context.Context, req *blogv1.UpdateSiteRequest) (*blogv1.Site, error) {
	if req.GetSite() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "site is required")
	}
	name, err := s.resolveSiteName(req.GetSite().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetSite(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateSite(ctx, name, prepared)
	if err != nil {
		return nil, siteError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *SiteService) ListSiteUsers(ctx context.Context, _ *blogv1.ListSiteUsersRequest) (*blogv1.ListSiteUsersResponse, error) {
	users, err := s.uc.ListSiteUsers(ctx)
	if err != nil {
		return nil, siteError(ctx, err)
	}
	return &blogv1.ListSiteUsersResponse{Users: users}, nil
}

func (s *SiteService) UpdateSiteUserRole(ctx context.Context, req *blogv1.UpdateSiteUserRoleRequest) (*blogv1.SiteUser, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateSiteUserRole(ctx, actor, req.GetUserId(), req.GetRole())
	if err != nil {
		return nil, siteError(ctx, err)
	}
	return updated, nil
}

func (s *SiteService) GetPublicSite(ctx context.Context, _ *blogv1.GetPublicSiteRequest) (*blogv1.GetPublicSiteResponse, error) {
	res, err := s.uc.GetPublicSite(ctx)
	if err != nil {
		return nil, siteError(ctx, err)
	}
	cleanSite, err := s.plan.ToResponse(res.GetSite())
	if err != nil {
		return nil, err
	}
	res.Site = cleanSite
	return res, nil
}

func siteError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return blogv1.ErrorSiteErrorReasonNotFound("site not found").WithCause(err)
	case errors.Is(err, biz.ErrUserProfileNotFound):
		return blogv1.ErrorSiteErrorReasonUserProfileNotFound("user profile not found").WithCause(err)
	case errors.Is(err, biz.ErrSelfDemotionForbidden):
		return blogv1.ErrorSiteErrorReasonSelfDemotionForbidden("cannot remove your own site admin role").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorSiteErrorReasonEtagMismatch("site settings were modified concurrently; refresh and retry").WithCause(err)
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return blogv1.ErrorSiteErrorReasonDownstreamUnavailable("downstream dependency is unavailable").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
