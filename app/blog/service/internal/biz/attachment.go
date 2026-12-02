package biz

import (
	"context"
	"fmt"
	"log/slog"
	"mime"
	"path/filepath"
	"strings"
	"time"

	blogattachmentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/attachment/v1"
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const defaultMaxUploadBytes int64 = 200 * 1024 * 1024

// AttachmentCreateParams carries normalized upload-ticket inputs into AttachmentRepo.
type AttachmentCreateParams struct {
	ID        string
	OwnerID   string
	Filename  string
	MimeType  string
	Kind      string
	SizeBytes int64
	ObjectKey string
	ETag      string
}

// AttachmentRepo persists attachment metadata and performs S3 presign/head/delete operations.
type AttachmentRepo interface {
	PresignPut(ctx context.Context, objectKey, mimeType string) (uploadURL string, headers map[string]string, expireTime time.Time, err error)
	StatObject(ctx context.Context, objectKey string) (sizeBytes int64, mimeType string, err error)
	DeleteObject(ctx context.Context, objectKey string) error
	CreateUploading(ctx context.Context, params AttachmentCreateParams) (*blogattachmentv1.Attachment, error)
	CompleteUpload(ctx context.Context, id string, sizeBytes int64, mimeType, kind, newETag string) (*blogattachmentv1.Attachment, error)
	GetAttachment(ctx context.Context, id string) (*blogattachmentv1.Attachment, error)
	ListAttachments(ctx context.Context, query corecrud.ListQuery, ownerFilter string) (corecrud.ListResult[*blogattachmentv1.Attachment], error)
	DeleteAttachment(ctx context.Context, id, expectedETag string) (ownerID, objectKey string, err error)
}

// AttachmentKindFromStorage maps stored attachment kind string to Protobuf enum.
func AttachmentKindFromStorage(s string) (blogattachmentv1.AttachmentKind, error) {
	switch s {
	case AttachmentKindImage:
		return blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, nil
	case AttachmentKindMedia:
		return blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_MEDIA, nil
	case AttachmentKindFile:
		return blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_FILE, nil
	default:
		return blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_UNSPECIFIED, fmt.Errorf("unknown stored attachment kind %q", s)
	}
}

// AttachmentKindToStorage maps Protobuf AttachmentKind enum to stored string.
func AttachmentKindToStorage(k blogattachmentv1.AttachmentKind) (string, error) {
	switch k {
	case blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_IMAGE:
		return AttachmentKindImage, nil
	case blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_MEDIA:
		return AttachmentKindMedia, nil
	case blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_FILE:
		return AttachmentKindFile, nil
	default:
		return "", fmt.Errorf("%w: unsupported attachment kind %v", ErrInvalidArgument, k)
	}
}

// AttachmentStatusFromStorage maps stored attachment status string to Protobuf enum.
func AttachmentStatusFromStorage(s string) (blogattachmentv1.AttachmentStatus, error) {
	switch s {
	case AttachmentStatusUploading:
		return blogattachmentv1.AttachmentStatus_ATTACHMENT_STATUS_UPLOADING, nil
	case AttachmentStatusReady:
		return blogattachmentv1.AttachmentStatus_ATTACHMENT_STATUS_READY, nil
	default:
		return blogattachmentv1.AttachmentStatus_ATTACHMENT_STATUS_UNSPECIFIED, fmt.Errorf("unknown stored attachment status %q", s)
	}
}

// ClassifyAttachment normalizes MIME type and classifies it into image, media, or file.
func ClassifyAttachment(rawMime, filename string) (string, string) {
	mediaType := strings.TrimSpace(rawMime)
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil && parsed != "" {
		mediaType = strings.ToLower(parsed)
	} else {
		mediaType = strings.ToLower(mediaType)
	}
	if mediaType == "" || mediaType == "application/octet-stream" {
		if guessed := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename))); guessed != "" {
			if parsed, _, err := mime.ParseMediaType(guessed); err == nil && parsed != "" {
				mediaType = strings.ToLower(parsed)
			}
		}
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	switch {
	case strings.HasPrefix(mediaType, "image/"):
		return mediaType, AttachmentKindImage
	case strings.HasPrefix(mediaType, "video/"), strings.HasPrefix(mediaType, "audio/"):
		return mediaType, AttachmentKindMedia
	default:
		return mediaType, AttachmentKindFile
	}
}

func sanitizeObjectExt(filename string) string {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filename)))
	if ext == "" || len(ext) > 16 {
		return ""
	}
	for _, r := range ext[1:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return ""
		}
	}
	return ext
}

// AttachmentUsecase coordinates browser presigned uploads, HeadObject completion, and ownership checks.
type AttachmentUsecase struct {
	siteID         string
	maxUploadBytes int64
	repo           AttachmentRepo
	roles          RoleRepo
	authorizer     *openfga.Authorizer
	log            *slog.Logger
}

// NewAttachmentUsecase constructs AttachmentUsecase.
func NewAttachmentUsecase(
	cfg *blogconfpb.Blog,
	repo AttachmentRepo,
	roles RoleRepo,
	authorizer *openfga.Authorizer,
	l *slog.Logger,
) (*AttachmentUsecase, error) {
	if repo == nil || roles == nil || authorizer == nil {
		return nil, fmt.Errorf("blog attachment usecase: dependency is nil")
	}
	if l == nil {
		l = slog.Default()
	}
	maxBytes := defaultMaxUploadBytes
	if cfg != nil && cfg.GetMaxUploadBytes() > 0 {
		maxBytes = cfg.GetMaxUploadBytes()
	}
	return &AttachmentUsecase{
		siteID:         resolveSiteID(cfg),
		maxUploadBytes: maxBytes,
		repo:           repo,
		roles:          roles,
		authorizer:     authorizer,
		log:            l.With("scope", "blog/biz/attachment"),
	}, nil
}

func (uc *AttachmentUsecase) CreateUploadTicket(
	ctx context.Context,
	actor security.Actor,
	req *blogattachmentv1.CreateUploadTicketRequest,
) (*blogattachmentv1.CreateUploadTicketResponse, error) {
	filename := strings.TrimSpace(filepath.Base(req.GetFilename()))
	if filename == "" || filename == "." || filename == "/" {
		return nil, fmt.Errorf("%w: filename is required", ErrInvalidArgument)
	}
	if req.GetSizeBytes() < 0 {
		return nil, fmt.Errorf("%w: size_bytes cannot be negative", ErrInvalidArgument)
	}
	if req.GetSizeBytes() > uc.maxUploadBytes {
		return nil, ErrFileTooLarge
	}

	id, err := NewID()
	if err != nil {
		return nil, err
	}
	etag, err := NewETag()
	if err != nil {
		return nil, err
	}
	mimeType, kind := ClassifyAttachment(req.GetMimeType(), filename)
	objectKey := fmt.Sprintf("attachments/%s/%s%s", time.Now().UTC().Format("2006/01"), id, sanitizeObjectExt(filename))

	uploadURL, headers, expireTime, err := uc.repo.PresignPut(ctx, objectKey, mimeType)
	if err != nil {
		return nil, err
	}

	if err := uc.roles.BindAttachmentOwner(ctx, uc.siteID, id, actor.ID); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	created, err := uc.repo.CreateUploading(ctx, AttachmentCreateParams{
		ID:        id,
		OwnerID:   actor.ID,
		Filename:  filename,
		MimeType:  mimeType,
		Kind:      kind,
		SizeBytes: req.GetSizeBytes(),
		ObjectKey: objectKey,
		ETag:      etag,
	})
	if err != nil {
		_ = uc.roles.UnbindAttachment(ctx, uc.siteID, id, actor.ID)
		return nil, err
	}

	return &blogattachmentv1.CreateUploadTicketResponse{
		Attachment:    created,
		UploadUrl:     uploadURL,
		UploadHeaders: headers,
		ExpireTime:    timestamppb.New(expireTime),
	}, nil
}

func (uc *AttachmentUsecase) CompleteAttachmentUpload(
	ctx context.Context,
	actor security.Actor,
	name blogattachmentv1.AttachmentName,
) (*blogattachmentv1.Attachment, error) {
	if err := checkCanManageResource(ctx, uc.authorizer, actor, AttachmentResourceType, name.Attachment, "attachment"); err != nil {
		return nil, err
	}
	current, err := uc.repo.GetAttachment(ctx, name.Attachment)
	if err != nil {
		return nil, err
	}
	if current.GetStatus() == blogattachmentv1.AttachmentStatus_ATTACHMENT_STATUS_READY {
		return current, nil
	}

	actualSize, headMime, err := uc.repo.StatObject(ctx, current.GetObjectKey())
	if err != nil {
		return nil, err
	}
	if actualSize > uc.maxUploadBytes {
		_ = uc.repo.DeleteObject(ctx, current.GetObjectKey())
		return nil, ErrFileTooLarge
	}

	effectiveMime := current.GetMimeType()
	if headMime != "" && headMime != "application/octet-stream" {
		effectiveMime = headMime
	}
	normalizedMime, kind := ClassifyAttachment(effectiveMime, current.GetFilename())
	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.CompleteUpload(ctx, name.Attachment, actualSize, normalizedMime, kind, newETag)
}

func (uc *AttachmentUsecase) GetAttachment(
	ctx context.Context,
	actor security.Actor,
	name blogattachmentv1.AttachmentName,
) (*blogattachmentv1.Attachment, error) {
	if err := checkCanManageResource(ctx, uc.authorizer, actor, AttachmentResourceType, name.Attachment, "attachment"); err != nil {
		return nil, err
	}
	return uc.repo.GetAttachment(ctx, name.Attachment)
}

func (uc *AttachmentUsecase) ListAttachments(
	ctx context.Context,
	actor security.Actor,
	query corecrud.ListQuery,
	allAuthors bool,
) (corecrud.ListResult[*blogattachmentv1.Attachment], error) {
	ownerFilter := actor.ID
	if allAuthors {
		admin, err := checkIsSiteAdmin(ctx, uc.authorizer, actor, uc.siteID)
		if err != nil {
			return corecrud.ListResult[*blogattachmentv1.Attachment]{}, err
		}
		if admin {
			ownerFilter = ""
		}
	}
	return uc.repo.ListAttachments(ctx, query, ownerFilter)
}

func (uc *AttachmentUsecase) DeleteAttachment(
	ctx context.Context,
	actor security.Actor,
	name blogattachmentv1.AttachmentName,
	expectedETag string,
) error {
	if err := checkCanManageResource(ctx, uc.authorizer, actor, AttachmentResourceType, name.Attachment, "attachment"); err != nil {
		return err
	}
	trimmedETag := strings.TrimSpace(expectedETag)
	current, err := uc.repo.GetAttachment(ctx, name.Attachment)
	if err != nil {
		return err
	}
	if trimmedETag != "" && current.GetEtag() != trimmedETag {
		return ErrEtagMismatch
	}
	if err := uc.repo.DeleteObject(ctx, current.GetObjectKey()); err != nil {
		return err
	}
	ownerID, _, err := uc.repo.DeleteAttachment(ctx, name.Attachment, trimmedETag)
	if err != nil {
		return err
	}
	if fgaErr := uc.roles.UnbindAttachment(ctx, uc.siteID, name.Attachment, ownerID); fgaErr != nil {
		uc.log.WarnContext(ctx, "unbind deleted attachment OpenFGA tuples failed", "attachment_id", name.Attachment, "err", fgaErr)
	}
	return nil
}
