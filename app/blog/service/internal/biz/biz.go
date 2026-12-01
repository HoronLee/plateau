// Package biz contains domain use cases, repository contracts, and business rules for app/blog.
package biz

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"

	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"github.com/google/uuid"
	"github.com/google/wire"
)

// ProviderSet wires all blog domain use cases.
var ProviderSet = wire.NewSet(
	NewAuthUsecase,
	NewProfileUsecase,
	NewSiteUsecase,
	NewCategoryUsecase,
	NewTagUsecase,
	NewPostUsecase,
	NewAttachmentUsecase,
	NewPageUsecase,
	NewLinkUsecase,
	NewCommentUsecase,
)

const (
	BlogResourceType       = "blog"
	PostResourceType       = "blog_post"
	AttachmentResourceType = "blog_attachment"
	CommentResourceType    = "blog_comment"

	RelationAdmin       = "admin"
	RelationAuthor      = "author"
	RelationSite        = "site"
	RelationPost        = "post"
	RelationOwner       = "owner"
	RelationCanManage   = "can_manage"
	RelationCanModerate = "can_moderate"

	PostStatusDraft     = "draft"
	PostStatusPublished = "published"
	PostStatusArchived  = "archived"

	PageStatusDraft     = "draft"
	PageStatusPublished = "published"

	AttachmentStatusUploading = "uploading"
	AttachmentStatusReady     = "ready"

	AttachmentKindImage = "image"
	AttachmentKindMedia = "media"
	AttachmentKindFile  = "file"

	CommentTargetPost  = "post"
	CommentTargetPage  = "page"
	CommentTargetLinks = "links"
)

var (
	ErrNotFound              = errors.New("resource not found")
	ErrCategoryNotFound      = errors.New("blog category not found")
	ErrTagNotFound           = errors.New("blog tag not found")
	ErrUserProfileNotFound   = errors.New("blog user profile not found")
	ErrGroupNotFound         = errors.New("link group not found")
	ErrLinkNotFound          = errors.New("friend link not found")
	ErrGroupNotEmpty         = errors.New("link group contains friend links")
	ErrSlugAlreadyExists     = errors.New("slug already exists")
	ErrReservedSlug          = errors.New("slug is reserved by blog routes")
	ErrEtagMismatch          = errors.New("etag mismatch")
	ErrInvalidState          = errors.New("invalid state transition")
	ErrUploadNotCompleted    = errors.New("attachment upload not completed")
	ErrFileTooLarge          = errors.New("attachment file exceeds maximum size")
	ErrCategoryInUse         = errors.New("category is referenced by active posts")
	ErrSelfDemotionForbidden = errors.New("cannot remove own site admin role")
	ErrTargetNotFound        = errors.New("comment target not found")
	ErrCommentsDisabled      = errors.New("comments are disabled on target")
	ErrAnonymousDisabled     = errors.New("anonymous comments are disabled")
	ErrRateLimited           = errors.New("comment submission rate limited")
	ErrInvalidParent         = errors.New("invalid parent comment")
	ErrSpamRejected          = errors.New("spam comment rejected")
	ErrInvalidArgument       = errors.New("invalid argument")
	ErrDownstreamUnavailable = errors.New("downstream dependency unavailable")
)

func checkRelationOnResource(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	relation, resourceType, resourceID, label string,
) error {
	allowed, err := authorizer.Check(ctx, actor, relation, resourceType, resourceID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	if !allowed {
		return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied on %s %s", label, resourceID)
	}
	return nil
}

func checkCanManageResource(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	resourceType, resourceID, label string,
) error {
	return checkRelationOnResource(ctx, authorizer, actor, RelationCanManage, resourceType, resourceID, label)
}

func checkIsSiteAdmin(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	siteID string,
) (bool, error) {
	allowed, err := authorizer.Check(ctx, actor, RelationAdmin, BlogResourceType, siteID)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return allowed, nil
}

func resolveSiteID(cfg *blogconfpb.Blog) string {
	if cfg != nil {
		if id := strings.TrimSpace(cfg.GetSiteId()); id != "" {
			return id
		}
	}
	return "default"
}

// NewID generates a canonical UUIDv7 string identifier.
func NewID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate UUIDv7: %w", err)
	}
	return id.String(), nil
}

// NewETag generates an opaque concurrency control token.
func NewETag() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate etag: %w", err)
	}
	return fmt.Sprintf("W/%q", hex.EncodeToString(raw[:])), nil
}

func shortSuffix() string {
	var raw [3]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// NormalizeSlug converts free-form input or titles into a clean URL-safe slug,
// falling back to the given prefix plus a random short suffix when no ASCII alphanumerics remain.
func NormalizeSlug(input, fallbackPrefix string) string {
	trimmed := strings.TrimSpace(strings.ToLower(input))
	var b strings.Builder
	prevDash := false
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == '_' || unicode.IsSpace(r) || r == '/':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 96 {
		slug = strings.Trim(slug[:96], "-")
	}
	if slug == "" {
		return fallbackPrefix + "-" + shortSuffix()
	}
	return slug
}
