package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security/authn/session"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// ProfileService adapts plateau.blog.v1.ProfileServiceServer to biz.ProfileUsecase.
type ProfileService struct {
	blogv1.UnimplementedProfileServiceServer
	uc   *biz.ProfileUsecase
	plan *corecrud.ResourcePlan[*blogv1.Profile]
}

// NewProfileService constructs ProfileService.
func NewProfileService(uc *biz.ProfileUsecase) (*ProfileService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog profile service: usecase is nil")
	}
	return &ProfileService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Profile](blogv1.ProfileCRUDDescriptor()),
	}, nil
}

func (s *ProfileService) GetMyProfile(ctx context.Context, _ *blogv1.GetMyProfileRequest) (*blogv1.Profile, error) {
	user, ok := session.UserFrom(ctx)
	if !ok {
		return nil, securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
	}
	profile, err := s.uc.GetMyProfile(ctx, user)
	if err != nil {
		return nil, profileError(ctx, err)
	}
	return s.plan.ToResponse(profile)
}

func (s *ProfileService) UpdateProfile(ctx context.Context, req *blogv1.UpdateProfileRequest) (*blogv1.Profile, error) {
	user, ok := session.UserFrom(ctx)
	if !ok {
		return nil, securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
	}
	if req.GetProfile() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "profile is required")
	}
	rawName := strings.TrimSpace(req.GetProfile().GetName())
	if rawName != "" {
		parsed, err := blogv1.ParseProfileName(rawName)
		if err != nil {
			return nil, err
		}
		if parsed.Profile != user.GetUserId() {
			return nil, securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("cannot modify another user's profile")
		}
	}
	prepared, err := s.plan.PrepareUpdate(req.GetProfile(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateMyProfile(ctx, user, prepared)
	if err != nil {
		return nil, profileError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *ProfileService) ListPublicAuthors(ctx context.Context, _ *blogv1.ListPublicAuthorsRequest) (*blogv1.ListPublicAuthorsResponse, error) {
	authors, err := s.uc.ListPublicAuthors(ctx)
	if err != nil {
		return nil, profileError(ctx, err)
	}
	return &blogv1.ListPublicAuthorsResponse{Authors: authors}, nil
}

func (s *ProfileService) GetPublicAuthor(ctx context.Context, req *blogv1.GetPublicAuthorRequest) (*blogv1.GetPublicAuthorResponse, error) {
	author, err := s.uc.GetPublicAuthor(ctx, req.GetSlug())
	if err != nil {
		return nil, profileError(ctx, err)
	}
	return &blogv1.GetPublicAuthorResponse{Author: author}, nil
}

func profileError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound), errors.Is(err, biz.ErrUserProfileNotFound):
		return blogv1.ErrorProfileErrorReasonNotFound("profile not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogv1.ErrorProfileErrorReasonSlugAlreadyExists("profile slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorProfileErrorReasonEtagMismatch("profile was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
