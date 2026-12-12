package biz

import (
	"context"
	"fmt"
	"strings"

	blogv1 "github.com/HoronLee/plateau/api/gen/go/plateau/blog/v1"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// ProfileRepo manages local OIDC snapshots, blog persona overrides, and public author projections.
type ProfileRepo interface {
	UpsertOIDCSnapshot(ctx context.Context, user *identityv1.User, defaultSlug, etag string) (*blogv1.Profile, error)
	GetProfile(ctx context.Context, userID string) (*blogv1.Profile, error)
	UpdateProfile(ctx context.Context, userID string, prepared corecrud.PreparedUpdate[*blogv1.Profile], slugOverride, newETag string) (*blogv1.Profile, error)
	ListAllSiteProfiles(ctx context.Context) ([]*blogv1.SiteUser, error)
	ListPublicAuthors(ctx context.Context, creatorUserIDs map[string]struct{}) ([]*blogv1.Author, error)
	GetPublicAuthorBySlug(ctx context.Context, slug string, creatorUserIDs map[string]struct{}) (*blogv1.Author, error)
}

// ProfileUsecase manages user-owned persona overrides and public author directories.
type ProfileUsecase struct {
	siteID string
	repo   ProfileRepo
	roles  RoleRepo
}

// NewProfileUsecase constructs ProfileUsecase.
func NewProfileUsecase(repo ProfileRepo, roles RoleRepo) (*ProfileUsecase, error) {
	if repo == nil || roles == nil {
		return nil, fmt.Errorf("blog profile usecase: dependency is nil")
	}
	return &ProfileUsecase{
		siteID: DefaultSiteID,
		repo:   repo,
		roles:  roles,
	}, nil
}

// SyncOIDCUser refreshes the local OIDC profile snapshot upon login or lazy initialization.
func (uc *ProfileUsecase) SyncOIDCUser(ctx context.Context, user *identityv1.User) (*blogv1.Profile, error) {
	seed := user.GetProfile().GetPreferredUsername()
	if strings.TrimSpace(seed) == "" {
		seed = user.GetProfile().GetNickname()
	}
	if strings.TrimSpace(seed) == "" {
		seed = user.GetProfile().GetName()
	}
	defaultSlug := NormalizeSlug(seed, "user")
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpsertOIDCSnapshot(ctx, user, defaultSlug, etag)
}

// GetMyProfile returns the caller's persona record, initializing from session user if needed.
func (uc *ProfileUsecase) GetMyProfile(ctx context.Context, user *identityv1.User) (*blogv1.Profile, error) {
	profile, err := uc.repo.GetProfile(ctx, user.GetUserId())
	if err != nil {
		return uc.SyncOIDCUser(ctx, user)
	}
	return profile, nil
}

// UpdateMyProfile updates the signed-in user's blog persona overrides.
func (uc *ProfileUsecase) UpdateMyProfile(ctx context.Context, user *identityv1.User, prepared corecrud.PreparedUpdate[*blogv1.Profile]) (*blogv1.Profile, error) {
	if _, err := uc.GetMyProfile(ctx, user); err != nil {
		return nil, err
	}
	var slugOverride string
	if prepared.Has(blogv1.ProfileUpdateFields.Slug) {
		slugOverride = NormalizeSlug(prepared.Resource().GetSlug(), "user")
	}
	newETag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateProfile(ctx, user.GetUserId(), prepared, slugOverride, newETag)
}

func (uc *ProfileUsecase) resolveCreatorIDs(ctx context.Context) map[string]struct{} {
	creators := make(map[string]struct{})
	if roleMap, err := uc.roles.ListDirectSiteRoles(ctx, uc.siteID); err == nil {
		for uid, r := range roleMap {
			if r == blogv1.BlogRole_BLOG_ROLE_ADMIN || r == blogv1.BlogRole_BLOG_ROLE_AUTHOR {
				creators[uid] = struct{}{}
			}
		}
	}
	return creators
}

func (uc *ProfileUsecase) ListPublicAuthors(ctx context.Context) ([]*blogv1.Author, error) {
	return uc.repo.ListPublicAuthors(ctx, uc.resolveCreatorIDs(ctx))
}

func (uc *ProfileUsecase) GetPublicAuthor(ctx context.Context, slug string) (*blogv1.Author, error) {
	trimmed := strings.TrimSpace(slug)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: slug is required", ErrInvalidArgument)
	}
	return uc.repo.GetPublicAuthorBySlug(ctx, trimmed, uc.resolveCreatorIDs(ctx))
}
