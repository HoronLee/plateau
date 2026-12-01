package data

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	blogattachmentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/attachment/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/attachment"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
	infras3 "github.com/Servora-Kit/plateau/infra/s3"
	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

const presignPutTTL = 15 * time.Minute

type attachmentRepo struct {
	ent        *entmodel.Client
	s3         *infras3.Client
	listFields *entcrud.ListFields[*entmodel.Attachment]
	mapper     *crudmapper.ResourceMapper[*blogattachmentv1.Attachment, entmodel.Attachment]

	bucketMu    sync.Mutex
	bucketReady bool
}

// NewAttachmentRepo constructs biz.AttachmentRepo backed by Ent and optional S3 client.
func NewAttachmentRepo(data *Data) (biz.AttachmentRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog attachment repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Attachment](
		entcrud.Columns(attachment.ValidColumn),
		entcrud.Bind(blogattachmentv1.AttachmentFields.AttachmentId, attachment.FieldID).Filter().Order(),
		entcrud.Bind(blogattachmentv1.AttachmentFields.Filename, attachment.FieldFilename).Filter().Order(),
		entcrud.Bind(blogattachmentv1.AttachmentFields.MimeType, attachment.FieldMimeType).Filter().Order(),
		entcrud.Bind(blogattachmentv1.AttachmentFields.Kind, attachment.FieldKind).Filter().Order().
			WithQueryConverter(attachmentKindQueryConverter).
			WithCursorConverter(attachmentKindCursorConverter),
		entcrud.Bind(blogattachmentv1.AttachmentFields.SizeBytes, attachment.FieldSizeBytes).Filter().Order(),
		entcrud.Bind(blogattachmentv1.AttachmentFields.CreateTime, attachment.FieldCreateTime).Filter().Order(),
		entcrud.Bind(blogattachmentv1.AttachmentFields.UpdateTime, attachment.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(blogattachmentv1.AttachmentFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](attachment.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Attachment ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*blogattachmentv1.Attachment, entmodel.Attachment](
		crudmapper.WithConverters(
			crudmapper.TypeConverter{
				SrcType: "",
				DstType: blogattachmentv1.AttachmentKind(0),
				Fn: func(source any) (any, error) {
					s, ok := source.(string)
					if !ok {
						return nil, fmt.Errorf("attachment kind source is %T", source)
					}
					return biz.AttachmentKindToProto(s), nil
				},
			},
			crudmapper.TypeConverter{
				SrcType: "",
				DstType: blogattachmentv1.AttachmentStatus(0),
				Fn: func(source any) (any, error) {
					s, ok := source.(string)
					if !ok {
						return nil, fmt.Errorf("attachment status source is %T", source)
					}
					return biz.AttachmentStatusToProto(s), nil
				},
			},
		),
		crudmapper.WithFieldMapping("ID", blogattachmentv1.AttachmentFields.AttachmentId),
		crudmapper.WithResourceName(func(po *entmodel.Attachment) (string, error) {
			return blogattachmentv1.NewAttachmentName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Attachment ResourceMapper: %w", err)
	}
	return &attachmentRepo{
		ent:        data.ent,
		s3:         data.s3,
		listFields: listFields,
		mapper:     mapper,
	}, nil
}

func attachmentKindQueryConverter(value corecrud.FilterValue) (any, error) {
	num, ok := value.EnumNumber()
	if !ok {
		return nil, fmt.Errorf("kind filter requires AttachmentKind enum")
	}
	stored, valid := biz.AttachmentKindFromProto(blogattachmentv1.AttachmentKind(num))
	if !valid {
		return nil, fmt.Errorf("unsupported AttachmentKind filter %v", blogattachmentv1.AttachmentKind(num))
	}
	return stored, nil
}

func attachmentKindCursorConverter(raw any) (any, error) {
	s, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("attachment kind cursor is %T, want string", raw)
	}
	protoKind := biz.AttachmentKindToProto(s)
	if protoKind == blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_UNSPECIFIED {
		return nil, fmt.Errorf("unknown stored attachment kind %q", s)
	}
	return int32(protoKind), nil
}

func (r *attachmentRepo) ensureBucket(ctx context.Context) error {
	if r.s3 == nil {
		return biz.ErrDownstreamUnavailable
	}
	r.bucketMu.Lock()
	defer r.bucketMu.Unlock()
	if r.bucketReady {
		return nil
	}
	if err := r.s3.EnsurePublicReadBucket(ctx); err != nil {
		return fmt.Errorf("%w: %w", biz.ErrDownstreamUnavailable, err)
	}
	r.bucketReady = true
	return nil
}

func isS3ObjectMissing(err error) bool {
	var notFound *s3types.NotFound
	var noSuchKey *s3types.NoSuchKey
	if errors.As(err, &notFound) || errors.As(err, &noSuchKey) {
		return true
	}
	var respErr *smithyhttp.ResponseError
	return errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound
}

func (r *attachmentRepo) PresignPut(ctx context.Context, objectKey, mimeType string) (string, map[string]string, time.Time, error) {
	if err := r.ensureBucket(ctx); err != nil {
		return "", nil, time.Time{}, err
	}
	expireAt := time.Now().UTC().Add(presignPutTTL)
	presigned, err := r.s3.Presign.PresignPutObject(ctx, &awss3.PutObjectInput{
		Bucket:      aws.String(r.s3.Bucket()),
		Key:         aws.String(objectKey),
		ContentType: aws.String(mimeType),
	}, awss3.WithPresignExpires(presignPutTTL))
	if err != nil {
		return "", nil, time.Time{}, fmt.Errorf("%w: presign put object: %w", biz.ErrDownstreamUnavailable, err)
	}
	headers := map[string]string{
		"Content-Type": mimeType,
	}
	for k, vals := range presigned.SignedHeader {
		if strings.EqualFold(k, "Host") || len(vals) == 0 {
			continue
		}
		headers[k] = vals[0]
	}
	return presigned.URL, headers, expireAt, nil
}

func (r *attachmentRepo) StatObject(ctx context.Context, objectKey string) (int64, string, error) {
	if r.s3 == nil {
		return 0, "", biz.ErrDownstreamUnavailable
	}
	out, err := r.s3.API.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(r.s3.Bucket()),
		Key:    aws.String(objectKey),
	})
	if err != nil {
		if isS3ObjectMissing(err) {
			return 0, "", biz.ErrUploadNotCompleted
		}
		return 0, "", fmt.Errorf("%w: head object: %w", biz.ErrDownstreamUnavailable, err)
	}
	return aws.ToInt64(out.ContentLength), aws.ToString(out.ContentType), nil
}

func (r *attachmentRepo) DeleteObject(ctx context.Context, objectKey string) error {
	if r.s3 == nil {
		return biz.ErrDownstreamUnavailable
	}
	_, err := r.s3.API.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(r.s3.Bucket()),
		Key:    aws.String(objectKey),
	})
	if err != nil && !isS3ObjectMissing(err) {
		return fmt.Errorf("%w: delete object: %w", biz.ErrDownstreamUnavailable, err)
	}
	return nil
}

func (r *attachmentRepo) projectAttachments(ctx context.Context, rows []*entmodel.Attachment) ([]*blogattachmentv1.Attachment, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	ownerSet := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		ownerSet[row.OwnerID] = struct{}{}
	}
	ownerIDs := make([]string, 0, len(ownerSet))
	for id := range ownerSet {
		ownerIDs = append(ownerIDs, id)
	}
	authors, err := loadAuthorsByIDs(ctx, r.ent, ownerIDs)
	if err != nil {
		return nil, err
	}

	items := r.mapper.ToDTOs(rows)
	for i, dto := range items {
		row := rows[i]
		if r.s3 != nil {
			dto.Url = r.s3.ObjectURL(row.ObjectKey)
		}
		dto.Owner = resolveOwnerAuthor(authors, row.OwnerID)
	}
	return items, nil
}

func (r *attachmentRepo) CreateUploading(ctx context.Context, params biz.AttachmentCreateParams) (*blogattachmentv1.Attachment, error) {
	saved, err := r.ent.Attachment.Create().
		SetID(params.ID).
		SetOwnerID(params.OwnerID).
		SetFilename(params.Filename).
		SetMimeType(params.MimeType).
		SetKind(params.Kind).
		SetSizeBytes(params.SizeBytes).
		SetObjectKey(params.ObjectKey).
		SetStatus(biz.AttachmentStatusUploading).
		SetEtag(params.ETag).
		Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("create uploading attachment: %w", err)
	}
	items, err := r.projectAttachments(ctx, []*entmodel.Attachment{saved})
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

func (r *attachmentRepo) CompleteUpload(ctx context.Context, id string, sizeBytes int64, mimeType, kind, newETag string) (*blogattachmentv1.Attachment, error) {
	saved, err := r.ent.Attachment.UpdateOneID(id).
		SetSizeBytes(sizeBytes).
		SetMimeType(mimeType).
		SetKind(kind).
		SetStatus(biz.AttachmentStatusReady).
		SetEtag(newETag).
		Save(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrNotFound, err)
		}
		return nil, fmt.Errorf("complete attachment upload: %w", err)
	}
	items, err := r.projectAttachments(ctx, []*entmodel.Attachment{saved})
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

func (r *attachmentRepo) GetAttachment(ctx context.Context, id string) (*blogattachmentv1.Attachment, error) {
	row, err := r.ent.Attachment.Get(ctx, id)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrNotFound, err)
		}
		return nil, err
	}
	items, err := r.projectAttachments(ctx, []*entmodel.Attachment{row})
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

func (r *attachmentRepo) ListAttachments(ctx context.Context, query corecrud.ListQuery, ownerFilter string) (corecrud.ListResult[*blogattachmentv1.Attachment], error) {
	q := r.ent.Attachment.Query().Where(attachment.StatusEQ(biz.AttachmentStatusReady))
	scope := []byte("blog.attachments.v1:all")
	if ownerFilter != "" {
		q = q.Where(attachment.OwnerIDEQ(ownerFilter))
		scope = []byte("blog.attachments.v1:owner:" + ownerFilter)
	}
	result, err := entcrud.List(ctx, q, query, r.listFields, scope)
	if err != nil {
		return corecrud.ListResult[*blogattachmentv1.Attachment]{}, err
	}
	items, err := r.projectAttachments(ctx, result.Items())
	if err != nil {
		return corecrud.ListResult[*blogattachmentv1.Attachment]{}, err
	}
	return corecrud.NewListResult(query, items, result.NextPageToken(), result.TotalSizePtr())
}

func (r *attachmentRepo) DeleteAttachment(ctx context.Context, id, expectedETag string) (string, string, error) {
	var ownerID, objectKey string
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Attachment.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		ownerID = current.OwnerID
		objectKey = current.ObjectKey
		return tx.Attachment.DeleteOneID(id).Exec(ctx)
	})
	return ownerID, objectKey, err
}
