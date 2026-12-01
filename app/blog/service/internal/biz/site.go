package biz

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// PublicSiteStats summarizes aggregate published content metrics for reader widgets.
type PublicSiteStats struct {
	Posts           int64
	Categories      int64
	Tags            int64
	TotalWordCount  int64
	EstablishedTime *time.Time
	LastUpdatedTime *time.Time
}

// SiteRepo manages global blog instance configuration and aggregate site counts.
type SiteRepo interface {
	GetSite(ctx context.Context, siteID string) (*blogsitev1.Site, error)
	UpdateSite(ctx context.Context, siteID string, prepared *corecrud.PreparedUpdate[*blogsitev1.Site], newETag string) (*blogsitev1.Site, error)
	CountPublicStats(ctx context.Context) (PublicSiteStats, error)
}

// RoleRepo manages direct OpenFGA relations on the blog instance and individual owned resources.
type RoleRepo interface {
	ListDirectSiteRoles(ctx context.Context, siteID string) (map[string]blogauthv1.BlogRole, error)
	SetDirectSiteRole(ctx context.Context, siteID, userID string, role blogauthv1.BlogRole) error
	BindPostOwner(ctx context.Context, siteID, postID, ownerUserID string) error
	UnbindPost(ctx context.Context, siteID, postID, ownerUserID string) error
	BindAttachmentOwner(ctx context.Context, siteID, attachmentID, ownerUserID string) error
	UnbindAttachment(ctx context.Context, siteID, attachmentID, ownerUserID string) error
	BindComment(ctx context.Context, siteID, commentID, postID, ownerUserID string) error
	UnbindCommentOwner(ctx context.Context, commentID, ownerUserID string) error
	UnbindComments(ctx context.Context, commentIDs []string) error
}

// SiteUsecase manages global blog settings, minimal site role assignments, and public site metadata.
type SiteUsecase struct {
	siteID     string
	siteRepo   SiteRepo
	profiles   ProfileRepo
	roles      RoleRepo
	authorizer *openfga.Authorizer
}

// NewSiteUsecase constructs SiteUsecase.
func NewSiteUsecase(
	cfg *blogconfpb.Blog,
	siteRepo SiteRepo,
	profiles ProfileRepo,
	roles RoleRepo,
	authorizer *openfga.Authorizer,
) (*SiteUsecase, error) {
	if siteRepo == nil || profiles == nil || roles == nil || authorizer == nil {
		return nil, fmt.Errorf("blog site usecase: dependency is nil")
	}
	return &SiteUsecase{
		siteID:     resolveSiteID(cfg),
		siteRepo:   siteRepo,
		profiles:   profiles,
		roles:      roles,
		authorizer: authorizer,
	}, nil
}

// DefaultSiteID returns the configured canonical site ID (defaulting to "default").
func (uc *SiteUsecase) DefaultSiteID() string {
	return uc.siteID
}

func (uc *SiteUsecase) validateTargetSite(name blogsitev1.SiteName) error {
	if name.Site != uc.siteID {
		return ErrNotFound
	}
	return nil
}

func (uc *SiteUsecase) GetSite(ctx context.Context, name blogsitev1.SiteName) (*blogsitev1.Site, error) {
	if err := uc.validateTargetSite(name); err != nil {
		return nil, err
	}
	return uc.siteRepo.GetSite(ctx, uc.siteID)
}

func (uc *SiteUsecase) UpdateSite(ctx context.Context, name blogsitev1.SiteName, prepared *corecrud.PreparedUpdate[*blogsitev1.Site]) (*blogsitev1.Site, error) {
	if err := uc.validateTargetSite(name); err != nil {
		return nil, err
	}
	res := prepared.Resource()
	if slices.Contains(prepared.WriteMask().GetPaths(), blogsitev1.SiteFields.Title.String()) {
		title := strings.TrimSpace(res.GetTitle())
		if title == "" {
			return nil, fmt.Errorf("%w: site title cannot be empty", ErrInvalidArgument)
		}
	}
	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.siteRepo.UpdateSite(ctx, uc.siteID, prepared, newETag)
}

func (uc *SiteUsecase) GetPublicSite(ctx context.Context) (*blogsitev1.GetPublicSiteResponse, error) {
	site, err := uc.siteRepo.GetSite(ctx, uc.siteID)
	if err != nil {
		return nil, err
	}
	stats, err := uc.siteRepo.CountPublicStats(ctx)
	if err != nil {
		return nil, err
	}
	resp := &blogsitev1.GetPublicSiteResponse{
		Site:               site,
		PublishedPostCount: stats.Posts,
		CategoryCount:      stats.Categories,
		TagCount:           stats.Tags,
		TotalWordCount:     stats.TotalWordCount,
	}
	if stats.EstablishedTime != nil {
		resp.EstablishedTime = timestamppb.New(*stats.EstablishedTime)
	} else if site.GetUpdateTime() != nil {
		resp.EstablishedTime = site.GetUpdateTime()
	}
	if stats.LastUpdatedTime != nil {
		resp.LastUpdatedTime = timestamppb.New(*stats.LastUpdatedTime)
	} else if site.GetUpdateTime() != nil {
		resp.LastUpdatedTime = site.GetUpdateTime()
	}
	return resp, nil
}

func (uc *SiteUsecase) ListSiteUsers(ctx context.Context) ([]*blogsitev1.SiteUser, error) {
	users, err := uc.profiles.ListAllSiteProfiles(ctx)
	if err != nil {
		return nil, err
	}
	roleMap, err := uc.roles.ListDirectSiteRoles(ctx, uc.siteID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	for _, u := range users {
		uid := u.GetProfile().GetUserId()
		if r, ok := roleMap[uid]; ok {
			u.Role = r
		} else {
			u.Role = blogauthv1.BlogRole_BLOG_ROLE_READER
		}
		if u.Role != blogauthv1.BlogRole_BLOG_ROLE_ADMIN && uid != "" {
			isAdmin, err := checkIsSiteAdmin(ctx, uc.authorizer, security.Actor{Type: security.ActorTypeHuman, ID: uid}, uc.siteID)
			if err != nil {
				return nil, err
			}
			if isAdmin {
				u.Role = blogauthv1.BlogRole_BLOG_ROLE_ADMIN
				u.InheritedAdmin = true
			}
		}
	}
	return users, nil
}

func (uc *SiteUsecase) UpdateSiteUserRole(ctx context.Context, actor security.Actor, targetUserID string, role blogauthv1.BlogRole) (*blogsitev1.SiteUser, error) {
	targetID := strings.TrimSpace(targetUserID)
	if targetID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}
	if actor.ID == targetID && role != blogauthv1.BlogRole_BLOG_ROLE_ADMIN {
		return nil, ErrSelfDemotionForbidden
	}

	users, err := uc.profiles.ListAllSiteProfiles(ctx)
	if err != nil {
		return nil, err
	}
	var target *blogsitev1.SiteUser
	for _, u := range users {
		if u.GetProfile().GetUserId() == targetID {
			target = u
			break
		}
	}
	if target == nil {
		return nil, ErrUserProfileNotFound
	}

	if err := uc.roles.SetDirectSiteRole(ctx, uc.siteID, targetID, role); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	target.Role = role
	return target, nil
}
