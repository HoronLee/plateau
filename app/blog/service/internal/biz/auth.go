package biz

import (
	"context"
	"fmt"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	blogconf "github.com/Servora-Kit/plateau/app/blog/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
)

// AuthUsecase coordinates OIDC login profile sync and session role resolution.
type AuthUsecase struct {
	siteID     string
	profiles   *ProfileUsecase
	authorizer *openfga.Authorizer
}

// NewAuthUsecase constructs AuthUsecase.
func NewAuthUsecase(cfg *blogconf.Blog, profiles *ProfileUsecase, authorizer *openfga.Authorizer) (*AuthUsecase, error) {
	if profiles == nil || authorizer == nil {
		return nil, fmt.Errorf("blog auth usecase: dependency is nil")
	}
	return &AuthUsecase{
		siteID:     resolveSiteID(cfg),
		profiles:   profiles,
		authorizer: authorizer,
	}, nil
}

// SyncLoginUser refreshes the local OIDC profile snapshot upon successful OIDC callback.
func (uc *AuthUsecase) SyncLoginUser(ctx context.Context, user *identityv1.User) (*blogprofilev1.Profile, error) {
	return uc.profiles.SyncOIDCUser(ctx, user)
}

// ResolveSession resolves the effective blog role and local persona for the signed-in user.
func (uc *AuthUsecase) ResolveSession(ctx context.Context, actor security.Actor, user *identityv1.User) (blogauthv1.BlogRole, *blogprofilev1.Profile, error) {
	checks, err := uc.authorizer.BatchCheck(ctx, []openfga.Request{
		{Actor: actor, Action: RelationAdmin, ResourceType: BlogResourceType, ResourceID: uc.siteID},
		{Actor: actor, Action: RelationAuthor, ResourceType: BlogResourceType, ResourceID: uc.siteID},
	})
	if err != nil {
		return blogauthv1.BlogRole_BLOG_ROLE_UNSPECIFIED, nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}

	role := blogauthv1.BlogRole_BLOG_ROLE_READER
	switch {
	case checks[0]:
		role = blogauthv1.BlogRole_BLOG_ROLE_ADMIN
	case checks[1]:
		role = blogauthv1.BlogRole_BLOG_ROLE_AUTHOR
	}

	profile, err := uc.profiles.GetMyProfile(ctx, user)
	if err != nil {
		return blogauthv1.BlogRole_BLOG_ROLE_UNSPECIFIED, nil, err
	}
	return role, profile, nil
}
