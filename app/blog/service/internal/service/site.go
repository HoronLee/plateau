package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// SiteService adapts plateau.blog.site.v1.SiteServiceServer to biz.SiteUsecase.
type SiteService struct {
	blogsitev1.UnimplementedSiteServiceServer
	uc   *biz.SiteUsecase
	plan *corecrud.ResourcePlan[*blogsitev1.Site]
}

// NewSiteService constructs SiteService.
func NewSiteService(uc *biz.SiteUsecase) (*SiteService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog site service: usecase is nil")
	}
	return &SiteService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogsitev1.Site](blogsitev1.SiteCRUDDescriptor()),
	}, nil
}

func (s *SiteService) resolveSiteName(raw string) (blogsitev1.SiteName, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return blogsitev1.NewSiteName(s.uc.DefaultSiteID()), nil
	}
	return blogsitev1.ParseSiteName(trimmed)
}

func (s *SiteService) GetSite(ctx context.Context, req *blogsitev1.GetSiteRequest) (*blogsitev1.Site, error) {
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

func (s *SiteService) UpdateSite(ctx context.Context, req *blogsitev1.UpdateSiteRequest) (*blogsitev1.Site, error) {
	if req.GetSite() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "site is required")
	}
	name, err := s.resolveSiteName(req.GetSite().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetSite(), req.GetUpdateMask(), corecrud.UpdateOptions{
		Etag: req.GetSite().GetEtag(),
	})
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateSite(ctx, name, &prepared)
	if err != nil {
		return nil, siteError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *SiteService) ListSiteUsers(ctx context.Context, _ *blogsitev1.ListSiteUsersRequest) (*blogsitev1.ListSiteUsersResponse, error) {
	users, err := s.uc.ListSiteUsers(ctx)
	if err != nil {
		return nil, siteError(ctx, err)
	}
	return &blogsitev1.ListSiteUsersResponse{Users: users}, nil
}

func (s *SiteService) UpdateSiteUserRole(ctx context.Context, req *blogsitev1.UpdateSiteUserRoleRequest) (*blogsitev1.SiteUser, error) {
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

func (s *SiteService) GetPublicSite(ctx context.Context, _ *blogsitev1.GetPublicSiteRequest) (*blogsitev1.GetPublicSiteResponse, error) {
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
		return blogsitev1.ErrorSiteErrorReasonNotFound("site not found").WithCause(err)
	case errors.Is(err, biz.ErrUserProfileNotFound):
		return blogsitev1.ErrorSiteErrorReasonUserProfileNotFound("user profile not found").WithCause(err)
	case errors.Is(err, biz.ErrSelfDemotionForbidden):
		return blogsitev1.ErrorSiteErrorReasonSelfDemotionForbidden("cannot remove your own site admin role").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogsitev1.ErrorSiteErrorReasonEtagMismatch("site settings were modified concurrently; refresh and retry").WithCause(err)
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return blogsitev1.ErrorSiteErrorReasonDownstreamUnavailable("downstream dependency is unavailable").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
