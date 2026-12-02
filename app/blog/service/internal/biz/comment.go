package biz

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogcommentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/comment/v1"
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
)

const (
	userShortWindow  = 3 * time.Second
	userShortMax     = 1
	userLongWindow   = 5 * time.Minute
	userLongMax      = 20
	guestShortWindow = 15 * time.Second
	guestShortMax    = 1
	guestLongWindow  = 10 * time.Minute
	guestLongMax     = 5
)

// CommentTargetMeta holds resolved target ownership and availability for comment creation.
type CommentTargetMeta struct {
	TargetType  string
	TargetID    string
	PostOwnerID string
}

// CommentWriteParams holds normalized persistence inputs including internal-only fields (guest_email, client_ip).
type CommentWriteParams struct {
	ID              string
	TargetType      string
	TargetID        string
	PostOwnerID     string
	ParentID        string
	OwnerID         string
	GuestName       string
	GuestEmail      string
	GuestWebsite    string
	ContentMarkdown string
	ClientIP        string
}

// CommentRepo persists dual-mode nested comments and enforces Redis submission rate limits.
type CommentRepo interface {
	CheckRateLimit(ctx context.Context, subjectKey string, shortWin time.Duration, shortMax int64, longWin time.Duration, longMax int64) (bool, error)
	ResolveTarget(ctx context.Context, targetType blogcommentv1.CommentTargetType, targetID string) (CommentTargetMeta, error)
	CreateComment(ctx context.Context, params CommentWriteParams) (*blogcommentv1.Comment, error)
	ListPublicComments(ctx context.Context, req *blogcommentv1.ListPublicCommentsRequest, isSiteAdmin func(ctx context.Context, userID string) bool) (*blogcommentv1.ListPublicCommentsResponse, error)
	ListStudioComments(ctx context.Context, req *blogcommentv1.ListStudioCommentsRequest, restrictPostOwnerID string, isSiteAdmin func(ctx context.Context, userID string) bool) (*blogcommentv1.ListStudioCommentsResponse, error)
	SetCommentPinned(ctx context.Context, commentID string, pinned bool, isSiteAdmin func(ctx context.Context, userID string) bool) (*blogcommentv1.Comment, error)
	DeleteComment(ctx context.Context, commentID string, cascadeThread bool) (removedIDs []string, tombstonedOwnerID string, err error)
}

// CommentUsecase coordinates OIDC/anonymous comment creation, rate limiting, and OpenFGA moderation.
type CommentUsecase struct {
	siteID     string
	siteRepo   SiteRepo
	repo       CommentRepo
	roles      RoleRepo
	authorizer *openfga.Authorizer
	log        *slog.Logger
}

// NewCommentUsecase constructs CommentUsecase.
func NewCommentUsecase(
	cfg *blogconfpb.Blog,
	siteRepo SiteRepo,
	repo CommentRepo,
	roles RoleRepo,
	authorizer *openfga.Authorizer,
	log *slog.Logger,
) (*CommentUsecase, error) {
	if siteRepo == nil || repo == nil || roles == nil || authorizer == nil {
		return nil, fmt.Errorf("blog comment usecase: dependency is nil")
	}
	if log == nil {
		log = slog.Default()
	}
	return &CommentUsecase{
		siteID:     resolveSiteID(cfg),
		siteRepo:   siteRepo,
		repo:       repo,
		roles:      roles,
		authorizer: authorizer,
		log:        log.With("scope", "blog/biz/comment"),
	}, nil
}

// CommentTargetTypeToStorage maps Protobuf CommentTargetType to stored string.
func CommentTargetTypeToStorage(t blogcommentv1.CommentTargetType) (string, error) {
	switch t {
	case blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_POST:
		return CommentTargetPost, nil
	case blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_PAGE:
		return CommentTargetPage, nil
	case blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_LINKS:
		return CommentTargetLinks, nil
	default:
		return "", fmt.Errorf("%w: invalid comment target_type", ErrInvalidArgument)
	}
}

// CommentTargetTypeFromStorage maps stored target type string to Protobuf enum.
func CommentTargetTypeFromStorage(s string) (blogcommentv1.CommentTargetType, error) {
	switch s {
	case CommentTargetPost:
		return blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_POST, nil
	case CommentTargetPage:
		return blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_PAGE, nil
	case CommentTargetLinks:
		return blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_LINKS, nil
	default:
		return blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_UNSPECIFIED, fmt.Errorf("unknown stored comment target_type %q", s)
	}
}

func (uc *CommentUsecase) adminResolver(ctx context.Context) func(context.Context, string) bool {
	direct, _ := uc.roles.ListDirectSiteRoles(ctx, uc.siteID)
	cache := make(map[string]bool, len(direct))
	for uid, role := range direct {
		if role == blogauthv1.BlogRole_BLOG_ROLE_ADMIN {
			cache[uid] = true
		}
	}
	return func(c context.Context, userID string) bool {
		if userID == "" {
			return false
		}
		if res, seen := cache[userID]; seen {
			return res
		}
		ok, err := checkIsSiteAdmin(c, uc.authorizer, security.Actor{Type: security.ActorTypeHuman, ID: userID}, uc.siteID)
		if err != nil {
			return false
		}
		cache[userID] = ok
		return ok
	}
}

func normalizeWebsiteURI(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%w: website must be a valid http(s) URL", ErrInvalidArgument)
	}
	return parsed.String(), nil
}

func (uc *CommentUsecase) ListPublicComments(
	ctx context.Context,
	req *blogcommentv1.ListPublicCommentsRequest,
) (*blogcommentv1.ListPublicCommentsResponse, error) {
	if _, err := uc.repo.ResolveTarget(ctx, req.GetTargetType(), req.GetTargetId()); err != nil {
		return nil, err
	}
	return uc.repo.ListPublicComments(ctx, req, uc.adminResolver(ctx))
}

func (uc *CommentUsecase) SubmitComment(
	ctx context.Context,
	actor security.Actor,
	clientIP string,
	req *blogcommentv1.SubmitCommentRequest,
) (*blogcommentv1.Comment, error) {
	content := strings.TrimSpace(req.GetContentMarkdown())
	if content == "" {
		return nil, fmt.Errorf("%w: comment content cannot be empty", ErrInvalidArgument)
	}
	targetMeta, err := uc.repo.ResolveTarget(ctx, req.GetTargetType(), req.GetTargetId())
	if err != nil {
		return nil, err
	}
	allowed, err := uc.repo.CheckRateLimit(ctx, "uid:"+actor.ID, userShortWindow, userShortMax, userLongWindow, userLongMax)
	if err != nil {
		uc.log.WarnContext(ctx, "redis rate limit check failed; allowing user comment", "error", err)
	} else if !allowed {
		return nil, ErrRateLimited
	}

	commentID, err := NewID()
	if err != nil {
		return nil, err
	}
	var postID string
	if targetMeta.TargetType == CommentTargetPost {
		postID = targetMeta.TargetID
	}
	if err := uc.roles.BindComment(ctx, uc.siteID, commentID, postID, actor.ID); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}

	created, err := uc.repo.CreateComment(ctx, CommentWriteParams{
		ID:              commentID,
		TargetType:      targetMeta.TargetType,
		TargetID:        targetMeta.TargetID,
		PostOwnerID:     targetMeta.PostOwnerID,
		ParentID:        strings.TrimSpace(req.GetParentId()),
		OwnerID:         actor.ID,
		ContentMarkdown: content,
		ClientIP:        clientIP,
	})
	if err != nil {
		_ = uc.roles.UnbindComments(ctx, []string{commentID})
		return nil, err
	}
	if uc.adminResolver(ctx)(ctx, actor.ID) {
		created.AuthorBadge = blogcommentv1.CommentAuthorBadge_COMMENT_AUTHOR_BADGE_ADMIN
	} else if targetMeta.PostOwnerID != "" && targetMeta.PostOwnerID == actor.ID {
		created.AuthorBadge = blogcommentv1.CommentAuthorBadge_COMMENT_AUTHOR_BADGE_AUTHOR
	}
	return created, nil
}

func (uc *CommentUsecase) SubmitAnonymousComment(
	ctx context.Context,
	clientIP string,
	req *blogcommentv1.SubmitAnonymousCommentRequest,
) (*blogcommentv1.Comment, error) {
	if strings.TrimSpace(req.GetHoneypot()) != "" {
		return nil, ErrSpamRejected
	}
	site, err := uc.siteRepo.GetSite(ctx, uc.siteID)
	if err != nil {
		return nil, err
	}
	if site.AllowAnonymousComment != nil && !site.GetAllowAnonymousComment() {
		return nil, ErrAnonymousDisabled
	}

	guestName := strings.TrimSpace(req.GetGuestName())
	content := strings.TrimSpace(req.GetContentMarkdown())
	if guestName == "" || content == "" {
		return nil, fmt.Errorf("%w: guest_name and content_markdown are required", ErrInvalidArgument)
	}
	guestWebsite, err := normalizeWebsiteURI(req.GetGuestWebsite())
	if err != nil {
		return nil, err
	}

	targetMeta, err := uc.repo.ResolveTarget(ctx, req.GetTargetType(), req.GetTargetId())
	if err != nil {
		return nil, err
	}

	ipKey := strings.TrimSpace(clientIP)
	if ipKey == "" {
		ipKey = "unknown"
	}
	allowed, err := uc.repo.CheckRateLimit(ctx, "ip:"+ipKey, guestShortWindow, guestShortMax, guestLongWindow, guestLongMax)
	if err != nil {
		uc.log.WarnContext(ctx, "redis rate limit check failed; allowing guest comment", "error", err)
	} else if !allowed {
		return nil, ErrRateLimited
	}

	commentID, err := NewID()
	if err != nil {
		return nil, err
	}
	var postID string
	if targetMeta.TargetType == CommentTargetPost {
		postID = targetMeta.TargetID
	}
	if err := uc.roles.BindComment(ctx, uc.siteID, commentID, postID, ""); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}

	created, err := uc.repo.CreateComment(ctx, CommentWriteParams{
		ID:              commentID,
		TargetType:      targetMeta.TargetType,
		TargetID:        targetMeta.TargetID,
		PostOwnerID:     targetMeta.PostOwnerID,
		ParentID:        strings.TrimSpace(req.GetParentId()),
		GuestName:       guestName,
		GuestEmail:      strings.TrimSpace(req.GetGuestEmail()),
		GuestWebsite:    guestWebsite,
		ContentMarkdown: content,
		ClientIP:        clientIP,
	})
	if err != nil {
		_ = uc.roles.UnbindComments(ctx, []string{commentID})
		return nil, err
	}
	return created, nil
}

func (uc *CommentUsecase) DeleteComment(
	ctx context.Context,
	actor security.Actor,
	name blogcommentv1.CommentName,
) error {
	if err := checkCanManageResource(ctx, uc.authorizer, actor, CommentResourceType, name.Comment, "comment"); err != nil {
		return err
	}
	canModerate, err := uc.authorizer.Check(ctx, actor, RelationCanModerate, CommentResourceType, name.Comment)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	removedIDs, tombstonedOwnerID, err := uc.repo.DeleteComment(ctx, name.Comment, canModerate)
	if err != nil {
		return err
	}
	if tombstonedOwnerID != "" {
		if err := uc.roles.UnbindCommentOwner(ctx, name.Comment, tombstonedOwnerID); err != nil {
			uc.log.WarnContext(ctx, "failed to unbind tombstoned comment owner tuple", "comment_id", name.Comment, "error", err)
		}
	}
	if len(removedIDs) > 0 {
		if err := uc.roles.UnbindComments(ctx, removedIDs); err != nil {
			uc.log.WarnContext(ctx, "failed to unbind deleted comment tuples", "comment_id", name.Comment, "error", err)
		}
	}
	return nil
}

func (uc *CommentUsecase) SetCommentPinned(
	ctx context.Context,
	actor security.Actor,
	name blogcommentv1.CommentName,
	pinned bool,
) (*blogcommentv1.Comment, error) {
	if err := checkRelationOnResource(ctx, uc.authorizer, actor, RelationCanModerate, CommentResourceType, name.Comment, "comment"); err != nil {
		return nil, err
	}
	return uc.repo.SetCommentPinned(ctx, name.Comment, pinned, uc.adminResolver(ctx))
}

func (uc *CommentUsecase) ListStudioComments(
	ctx context.Context,
	actor security.Actor,
	req *blogcommentv1.ListStudioCommentsRequest,
) (*blogcommentv1.ListStudioCommentsResponse, error) {
	isAdmin, err := checkIsSiteAdmin(ctx, uc.authorizer, actor, uc.siteID)
	if err != nil {
		return nil, err
	}
	restrictOwner := actor.ID
	if isAdmin {
		restrictOwner = ""
	}
	return uc.repo.ListStudioComments(ctx, req, restrictOwner, uc.adminResolver(ctx))
}
