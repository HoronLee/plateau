package biz

import (
	"context"
	"fmt"
	"slices"
	"strings"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
)

// ProfileRepo manages local OIDC snapshots, blog persona overrides, and public author projections.
type ProfileRepo interface {
	UpsertOIDCSnapshot(ctx context.Context, user *userpb.User, defaultSlug, etag string) (*blogprofilev1.Profile, error)
	GetProfile(ctx context.Context, userID string) (*blogprofilev1.Profile, error)
	UpdateProfile(ctx context.Context, userID string, prepared *corecrud.PreparedUpdate[*blogprofilev1.Profile], slugOverride, newETag string) (*blogprofilev1.Profile, error)
	ListAllSiteProfiles(ctx context.Context) ([]*blogsitev1.SiteUser, error)
	ListPublicAuthors(ctx context.Context, creatorUserIDs map[string]struct{}) ([]*blogprofilev1.Author, error)
	GetPublicAuthorBySlug(ctx context.Context, slug string, creatorUserIDs map[string]struct{}) (*blogprofilev1.Author, error)
}

// ProfileUsecase manages user-owned persona overrides and public author directories.
type ProfileUsecase struct {
	siteID string
	repo   ProfileRepo
	roles  RoleRepo
}

// NewProfileUsecase constructs ProfileUsecase.
func NewProfileUsecase(cfg *blogconfpb.Blog, repo ProfileRepo, roles RoleRepo) (*ProfileUsecase, error) {
	if repo == nil || roles == nil {
		return nil, fmt.Errorf("blog profile usecase: dependency is nil")
	}
	return &ProfileUsecase{
		siteID: resolveSiteID(cfg),
		repo:   repo,
		roles:  roles,
	}, nil
}

// SyncOIDCUser refreshes the local OIDC profile snapshot upon login or lazy initialization.
func (uc *ProfileUsecase) SyncOIDCUser(ctx context.Context, user *userpb.User) (*blogprofilev1.Profile, error) {
	seed := user.GetProfile().GetPreferredUsername()
	if strings.TrimSpace(seed) == "" {
		seed = user.GetProfile().GetNickname()
	}
	if strings.TrimSpace(seed) == "" {
		seed = user.GetProfile().GetName()
	}
	defaultSlug := NormalizeSlug(seed, "user")
	etag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpsertOIDCSnapshot(ctx, user, defaultSlug, etag)
}

// GetMyProfile returns the caller's persona record, initializing from session user if needed.
func (uc *ProfileUsecase) GetMyProfile(ctx context.Context, user *userpb.User) (*blogprofilev1.Profile, error) {
	profile, err := uc.repo.GetProfile(ctx, user.GetUserId())
	if err != nil {
		return uc.SyncOIDCUser(ctx, user)
	}
	return profile, nil
}

// UpdateMyProfile updates the signed-in user's blog persona overrides.
func (uc *ProfileUsecase) UpdateMyProfile(ctx context.Context, user *userpb.User, prepared *corecrud.PreparedUpdate[*blogprofilev1.Profile]) (*blogprofilev1.Profile, error) {
	if _, err := uc.GetMyProfile(ctx, user); err != nil {
		return nil, err
	}
	var slugOverride string
	if slices.Contains(prepared.WriteMask().GetPaths(), blogprofilev1.ProfileFields.Slug.String()) {
		slugOverride = NormalizeSlug(prepared.Resource().GetSlug(), "user")
	}
	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateProfile(ctx, user.GetUserId(), prepared, slugOverride, newETag)
}

func (uc *ProfileUsecase) resolveCreatorIDs(ctx context.Context) map[string]struct{} {
	creators := make(map[string]struct{})
	if roleMap, err := uc.roles.ListDirectSiteRoles(ctx, uc.siteID); err == nil {
		for uid, r := range roleMap {
			if r == blogauthv1.BlogRole_BLOG_ROLE_ADMIN || r == blogauthv1.BlogRole_BLOG_ROLE_AUTHOR {
				creators[uid] = struct{}{}
			}
		}
	}
	return creators
}

func (uc *ProfileUsecase) ListPublicAuthors(ctx context.Context) ([]*blogprofilev1.Author, error) {
	return uc.repo.ListPublicAuthors(ctx, uc.resolveCreatorIDs(ctx))
}

func (uc *ProfileUsecase) GetPublicAuthor(ctx context.Context, slug string) (*blogprofilev1.Author, error) {
	trimmed := strings.TrimSpace(slug)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: slug is required", ErrInvalidArgument)
	}
	return uc.repo.GetPublicAuthorBySlug(ctx, trimmed, uc.resolveCreatorIDs(ctx))
}
