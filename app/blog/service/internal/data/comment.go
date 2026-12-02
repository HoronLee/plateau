package data

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	blogcommentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/comment/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/comment"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/page"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/post"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	goredis "github.com/redis/go-redis/v9"
)

var dualWindowRateLimitLua = goredis.NewScript(`
local sCount = redis.call("INCR", KEYS[1])
if sCount == 1 then
  redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
if sCount > tonumber(ARGV[2]) then
  return 0
end
local lCount = redis.call("INCR", KEYS[2])
if lCount == 1 then
  redis.call("PEXPIRE", KEYS[2], ARGV[3])
end
if lCount > tonumber(ARGV[4]) then
  return 0
end
return 1
`)

type commentRepo struct {
	ent    *entmodel.Client
	redis  *goredis.Client
	mapper *crudmapper.ResourceMapper[*blogcommentv1.Comment, entmodel.Comment]
}

// NewCommentRepo constructs biz.CommentRepo backed by Ent, ResourceMapper, and optional Redis.
func NewCommentRepo(data *Data) (biz.CommentRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog comment repo: data is nil")
	}
	mapper, err := crudmapper.NewResourceMapper[*blogcommentv1.Comment, entmodel.Comment](
		crudmapper.WithEnum(biz.CommentTargetTypeFromStorage),
		crudmapper.WithFieldMapping("ID", blogcommentv1.CommentFields.CommentId),
		crudmapper.WithFieldMapping("TargetID", blogcommentv1.CommentFields.TargetId),
		crudmapper.WithFieldMapping("RootID", blogcommentv1.CommentFields.RootId),
		crudmapper.WithFieldMapping("ParentID", blogcommentv1.CommentFields.ParentId),
		crudmapper.WithResourceName(func(po *entmodel.Comment) (string, error) {
			return blogcommentv1.NewCommentName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Comment ResourceMapper: %w", err)
	}
	return &commentRepo{ent: data.ent, redis: data.redis, mapper: mapper}, nil
}

func (r *commentRepo) CheckRateLimit(
	ctx context.Context,
	subjectKey string,
	shortWin time.Duration,
	shortMax int64,
	longWin time.Duration,
	longMax int64,
) (bool, error) {
	if r.redis == nil {
		return true, nil
	}
	keys := []string{
		"blog:rl:comment:short:" + subjectKey,
		"blog:rl:comment:long:" + subjectKey,
	}
	res, err := dualWindowRateLimitLua.Run(
		ctx,
		r.redis,
		keys,
		shortWin.Milliseconds(),
		shortMax,
		longWin.Milliseconds(),
		longMax,
	).Int64()
	if err != nil {
		return true, err
	}
	return res == 1, nil
}

func (r *commentRepo) ResolveTarget(
	ctx context.Context,
	targetType blogcommentv1.CommentTargetType,
	targetID string,
) (biz.CommentTargetMeta, error) {
	storedType, err := biz.CommentTargetTypeToStorage(targetType)
	if err != nil {
		return biz.CommentTargetMeta{}, err
	}
	trimmedID := strings.TrimSpace(targetID)

	switch storedType {
	case biz.CommentTargetPost:
		if trimmedID == "" {
			return biz.CommentTargetMeta{}, fmt.Errorf("%w: post target_id is required", biz.ErrInvalidArgument)
		}
		row, err := r.ent.Post.Query().
			Where(post.IDEQ(trimmedID), post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).
			Select(post.FieldID, post.FieldOwnerID).
			Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return biz.CommentTargetMeta{}, errors.Join(biz.ErrTargetNotFound, err)
			}
			return biz.CommentTargetMeta{}, err
		}
		return biz.CommentTargetMeta{
			TargetType:  biz.CommentTargetPost,
			TargetID:    row.ID,
			PostOwnerID: row.OwnerID,
		}, nil

	case biz.CommentTargetPage:
		if trimmedID == "" {
			return biz.CommentTargetMeta{}, fmt.Errorf("%w: page target_id is required", biz.ErrInvalidArgument)
		}
		row, err := r.ent.Page.Query().
			Where(page.IDEQ(trimmedID), page.StatusEQ(biz.PageStatusPublished)).
			Select(page.FieldID, page.FieldAllowComment).
			Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return biz.CommentTargetMeta{}, errors.Join(biz.ErrTargetNotFound, err)
			}
			return biz.CommentTargetMeta{}, err
		}
		if !row.AllowComment {
			return biz.CommentTargetMeta{}, biz.ErrCommentsDisabled
		}
		return biz.CommentTargetMeta{
			TargetType: biz.CommentTargetPage,
			TargetID:   row.ID,
		}, nil

	case biz.CommentTargetLinks:
		row, err := r.ent.Page.Query().
			Where(page.SlugEQ("links"), page.StatusEQ(biz.PageStatusPublished)).
			Select(page.FieldAllowComment).
			Only(ctx)
		if err != nil && !entmodel.IsNotFound(err) {
			return biz.CommentTargetMeta{}, err
		}
		if row != nil && !row.AllowComment {
			return biz.CommentTargetMeta{}, biz.ErrCommentsDisabled
		}
		return biz.CommentTargetMeta{
			TargetType: biz.CommentTargetLinks,
			TargetID:   "links",
		}, nil

	default:
		return biz.CommentTargetMeta{}, biz.ErrInvalidArgument
	}
}

func cravatarURL(email string) string {
	normalized := strings.ToLower(strings.TrimSpace(email))
	if normalized == "" {
		return "https://cn.cravatar.com/avatar/?d=mp&s=96"
	}
	sum := md5.Sum([]byte(normalized))
	return "https://cn.cravatar.com/avatar/" + hex.EncodeToString(sum[:]) + "?d=mp&s=96"
}

func collectOwnerIDs(rows []*entmodel.Comment) []string {
	seen := make(map[string]struct{}, len(rows))
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.OwnerID != "" && !row.Deleted {
			if _, ok := seen[row.OwnerID]; !ok {
				seen[row.OwnerID] = struct{}{}
				out = append(out, row.OwnerID)
			}
		}
	}
	return out
}

func commentDisplayName(row *entmodel.Comment, authors map[string]*blogprofilev1.Author) string {
	if row.Deleted {
		return "已删除"
	}
	if row.OwnerID != "" {
		return resolveOwnerAuthor(authors, row.OwnerID).GetDisplayName()
	}
	return row.GuestName
}

func (r *commentRepo) projectPublicComment(
	row *entmodel.Comment,
	authors map[string]*blogprofilev1.Author,
	ctx context.Context,
	isSiteAdmin func(context.Context, string) bool,
) *blogcommentv1.Comment {
	dto := r.mapper.ToDTO(row)
	if row.Deleted {
		dto.DisplayName = "已删除"
		dto.ReplyToName = ""
		dto.ContentMarkdown = ""
		return dto
	}

	if row.OwnerID != "" {
		author := resolveOwnerAuthor(authors, row.OwnerID)
		dto.DisplayName = author.GetDisplayName()
		dto.AvatarUri = author.GetAvatarUri()
		dto.AuthorSlug = author.GetSlug()
		dto.OwnerUserId = row.OwnerID
		for _, link := range author.GetSocialLinks() {
			if link.GetUri() != "" {
				dto.WebsiteUri = link.GetUri()
				break
			}
		}
		if isSiteAdmin != nil && isSiteAdmin(ctx, row.OwnerID) {
			dto.AuthorBadge = blogcommentv1.CommentAuthorBadge_COMMENT_AUTHOR_BADGE_ADMIN
		} else if row.PostOwnerID != "" && row.PostOwnerID == row.OwnerID {
			dto.AuthorBadge = blogcommentv1.CommentAuthorBadge_COMMENT_AUTHOR_BADGE_AUTHOR
		}
	} else {
		dto.DisplayName = row.GuestName
		dto.AvatarUri = cravatarURL(row.GuestEmail)
		dto.WebsiteUri = row.GuestWebsite
		dto.AuthorBadge = blogcommentv1.CommentAuthorBadge_COMMENT_AUTHOR_BADGE_GUEST
	}
	return dto
}

func parseOffsetToken(token string) int {
	n, err := strconv.Atoi(strings.TrimSpace(token))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func normalizePageSize(size, def, maxSize int32) int {
	if size <= 0 {
		return int(def)
	}
	if size > maxSize {
		return int(maxSize)
	}
	return int(size)
}

func (r *commentRepo) CreateComment(ctx context.Context, params biz.CommentWriteParams) (*blogcommentv1.Comment, error) {
	var rootID, parentID, replyToName string
	if params.ParentID != "" {
		parent, err := r.ent.Comment.Get(ctx, params.ParentID)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return nil, errors.Join(biz.ErrInvalidParent, err)
			}
			return nil, err
		}
		if parent.Deleted || parent.TargetType != params.TargetType || parent.TargetID != params.TargetID {
			return nil, biz.ErrInvalidParent
		}
		parentID = parent.ID
		if parent.RootID == "" {
			rootID = parent.ID
		} else {
			rootID = parent.RootID
			authors, err := loadAuthorsByIDs(ctx, r.ent, collectOwnerIDs([]*entmodel.Comment{parent}))
			if err != nil {
				return nil, err
			}
			replyToName = commentDisplayName(parent, authors)
		}
	}

	saved, err := r.ent.Comment.Create().
		SetID(params.ID).
		SetTargetType(params.TargetType).
		SetTargetID(params.TargetID).
		SetPostOwnerID(params.PostOwnerID).
		SetRootID(rootID).
		SetParentID(parentID).
		SetReplyToName(replyToName).
		SetOwnerID(params.OwnerID).
		SetGuestName(params.GuestName).
		SetGuestEmail(params.GuestEmail).
		SetGuestWebsite(params.GuestWebsite).
		SetContentMarkdown(params.ContentMarkdown).
		SetClientIP(params.ClientIP).
		Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("create comment: %w", err)
	}

	authors, err := loadAuthorsByIDs(ctx, r.ent, collectOwnerIDs([]*entmodel.Comment{saved}))
	if err != nil {
		return nil, err
	}
	return r.projectPublicComment(saved, authors, ctx, nil), nil
}

func (r *commentRepo) ListPublicComments(
	ctx context.Context,
	req *blogcommentv1.ListPublicCommentsRequest,
	isSiteAdmin func(context.Context, string) bool,
) (*blogcommentv1.ListPublicCommentsResponse, error) {
	storedType, _ := biz.CommentTargetTypeToStorage(req.GetTargetType())
	targetID := strings.TrimSpace(req.GetTargetId())
	if storedType == biz.CommentTargetLinks {
		targetID = "links"
	}

	totalActive, err := r.ent.Comment.Query().
		Where(
			comment.TargetTypeEQ(storedType),
			comment.TargetIDEQ(targetID),
			comment.DeletedEQ(false),
		).
		Count(ctx)
	if err != nil {
		return nil, err
	}

	limit := normalizePageSize(req.GetPageSize(), 20, 50)
	offset := parseOffsetToken(req.GetPageToken())

	roots, err := r.ent.Comment.Query().
		Where(
			comment.TargetTypeEQ(storedType),
			comment.TargetIDEQ(targetID),
			comment.RootIDEQ(""),
		).
		Order(entmodel.Desc(comment.FieldPinned), entmodel.Desc(comment.FieldCreateTime)).
		Offset(offset).
		Limit(limit + 1).
		All(ctx)
	if err != nil {
		return nil, err
	}

	var nextToken string
	if len(roots) > limit {
		roots = roots[:limit]
		nextToken = strconv.Itoa(offset + limit)
	}
	if len(roots) == 0 {
		return &blogcommentv1.ListPublicCommentsResponse{
			TotalCount: int64(totalActive),
		}, nil
	}

	rootIDs := make([]string, 0, len(roots))
	for _, root := range roots {
		rootIDs = append(rootIDs, root.ID)
	}
	replies, err := r.ent.Comment.Query().
		Where(comment.RootIDIn(rootIDs...), comment.DeletedEQ(false)).
		Order(entmodel.Asc(comment.FieldCreateTime)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	allRows := make([]*entmodel.Comment, 0, len(roots)+len(replies))
	allRows = append(allRows, roots...)
	allRows = append(allRows, replies...)
	authors, err := loadAuthorsByIDs(ctx, r.ent, collectOwnerIDs(allRows))
	if err != nil {
		return nil, err
	}

	repliesByRoot := make(map[string][]*blogcommentv1.Comment, len(roots))
	for _, rep := range replies {
		repliesByRoot[rep.RootID] = append(repliesByRoot[rep.RootID], r.projectPublicComment(rep, authors, ctx, isSiteAdmin))
	}

	items := make([]*blogcommentv1.Comment, 0, len(roots))
	for _, root := range roots {
		rootDTO := r.projectPublicComment(root, authors, ctx, isSiteAdmin)
		rootDTO.Replies = repliesByRoot[root.ID]
		if root.Deleted && len(rootDTO.Replies) == 0 {
			continue
		}
		items = append(items, rootDTO)
	}

	return &blogcommentv1.ListPublicCommentsResponse{
		Comments:      items,
		NextPageToken: nextToken,
		TotalCount:    int64(totalActive),
	}, nil
}

func (r *commentRepo) SetCommentPinned(
	ctx context.Context,
	commentID string,
	pinned bool,
	isSiteAdmin func(context.Context, string) bool,
) (*blogcommentv1.Comment, error) {
	current, err := r.ent.Comment.Get(ctx, commentID)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrNotFound, err)
		}
		return nil, err
	}
	if current.Deleted || current.RootID != "" {
		return nil, fmt.Errorf("%w: only active top-level comments can be pinned", biz.ErrInvalidArgument)
	}

	updated, err := r.ent.Comment.UpdateOneID(commentID).SetPinned(pinned).Save(ctx)
	if err != nil {
		return nil, err
	}
	authors, err := loadAuthorsByIDs(ctx, r.ent, collectOwnerIDs([]*entmodel.Comment{updated}))
	if err != nil {
		return nil, err
	}
	return r.projectPublicComment(updated, authors, ctx, isSiteAdmin), nil
}

func (r *commentRepo) DeleteComment(ctx context.Context, commentID string, cascadeThread bool) ([]string, string, error) {
	var removedIDs []string
	var tombstonedOwnerID string
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Comment.Get(ctx, commentID)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrNotFound, err)
			}
			return err
		}

		if current.RootID == "" {
			children, err := tx.Comment.Query().
				Where(comment.RootIDEQ(commentID)).
				Select(comment.FieldID).
				All(ctx)
			if err != nil {
				return err
			}
			if len(children) > 0 && !cascadeThread {
				tombstonedOwnerID = current.OwnerID
				_, err = tx.Comment.UpdateOneID(commentID).
					SetDeleted(true).
					SetPinned(false).
					SetContentMarkdown("").
					SetOwnerID("").
					SetGuestName("").
					SetGuestEmail("").
					SetGuestWebsite("").
					SetClientIP("").
					Save(ctx)
				return err
			}
			removedIDs = make([]string, 0, len(children)+1)
			removedIDs = append(removedIDs, commentID)
			for _, ch := range children {
				removedIDs = append(removedIDs, ch.ID)
			}
			if len(children) > 0 {
				if _, err := tx.Comment.Delete().Where(comment.RootIDEQ(commentID)).Exec(ctx); err != nil {
					return err
				}
			}
			return tx.Comment.DeleteOneID(commentID).Exec(ctx)
		}

		removedIDs = []string{commentID}
		if err := tx.Comment.DeleteOneID(commentID).Exec(ctx); err != nil {
			return err
		}
		// Clean up tombstone root automatically if its last reply was just removed.
		parentRoot, err := tx.Comment.Get(ctx, current.RootID)
		if err == nil && parentRoot.Deleted {
			rem, countErr := tx.Comment.Query().Where(comment.RootIDEQ(parentRoot.ID)).Count(ctx)
			if countErr == nil && rem == 0 {
				if delErr := tx.Comment.DeleteOneID(parentRoot.ID).Exec(ctx); delErr == nil {
					removedIDs = append(removedIDs, parentRoot.ID)
				}
			}
		}
		return nil
	})
	return removedIDs, tombstonedOwnerID, err
}

func (r *commentRepo) ListStudioComments(
	ctx context.Context,
	req *blogcommentv1.ListStudioCommentsRequest,
	restrictPostOwnerID string,
	isSiteAdmin func(context.Context, string) bool,
) (*blogcommentv1.ListStudioCommentsResponse, error) {
	q := r.ent.Comment.Query().Where(comment.DeletedEQ(false))
	if restrictPostOwnerID != "" {
		q = q.Where(comment.PostOwnerIDEQ(restrictPostOwnerID))
	}
	if req.GetTargetType() != blogcommentv1.CommentTargetType_COMMENT_TARGET_TYPE_UNSPECIFIED {
		if stored, err := biz.CommentTargetTypeToStorage(req.GetTargetType()); err == nil {
			q = q.Where(comment.TargetTypeEQ(stored))
		}
	}
	if kw := strings.TrimSpace(req.GetKeyword()); kw != "" {
		q = q.Where(comment.Or(
			comment.ContentMarkdownContainsFold(kw),
			comment.GuestNameContainsFold(kw),
			comment.GuestEmailContainsFold(kw),
		))
	}

	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, err
	}

	limit := normalizePageSize(req.GetPageSize(), 20, 50)
	offset := parseOffsetToken(req.GetPageToken())
	rows, err := q.
		Order(entmodel.Desc(comment.FieldCreateTime)).
		Offset(offset).
		Limit(limit + 1).
		All(ctx)
	if err != nil {
		return nil, err
	}

	var nextToken string
	if len(rows) > limit {
		rows = rows[:limit]
		nextToken = strconv.Itoa(offset + limit)
	}
	if len(rows) == 0 {
		return &blogcommentv1.ListStudioCommentsResponse{TotalCount: int64(total)}, nil
	}

	authors, err := loadAuthorsByIDs(ctx, r.ent, collectOwnerIDs(rows))
	if err != nil {
		return nil, err
	}

	var postIDs, pageIDs []string
	for _, row := range rows {
		switch row.TargetType {
		case biz.CommentTargetPost:
			postIDs = append(postIDs, row.TargetID)
		case biz.CommentTargetPage:
			pageIDs = append(pageIDs, row.TargetID)
		}
	}

	type navMeta struct {
		title string
		path  string
	}
	postMap := make(map[string]navMeta)
	if len(postIDs) > 0 {
		pRows, err := r.ent.Post.Query().Where(post.IDIn(postIDs...)).Select(post.FieldID, post.FieldTitle, post.FieldSlug).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range pRows {
			postMap[p.ID] = navMeta{title: p.Title, path: "/posts/" + p.Slug}
		}
	}
	pageMap := make(map[string]navMeta)
	if len(pageIDs) > 0 {
		pgRows, err := r.ent.Page.Query().Where(page.IDIn(pageIDs...)).Select(page.FieldID, page.FieldTitle, page.FieldSlug).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, pg := range pgRows {
			pageMap[pg.ID] = navMeta{title: pg.Title, path: "/" + pg.Slug}
		}
	}

	items := make([]*blogcommentv1.StudioComment, 0, len(rows))
	for _, row := range rows {
		dto := r.projectPublicComment(row, authors, ctx, isSiteAdmin)
		var title, path string
		switch row.TargetType {
		case biz.CommentTargetPost:
			if m, ok := postMap[row.TargetID]; ok {
				title = m.title
				path = m.path + "#comment-" + row.ID
			}
		case biz.CommentTargetPage:
			if m, ok := pageMap[row.TargetID]; ok {
				title = m.title
				path = m.path + "#comment-" + row.ID
			}
		case biz.CommentTargetLinks:
			title = "友情链接"
			path = "/links#comment-" + row.ID
		}
		items = append(items, &blogcommentv1.StudioComment{
			Comment:     dto,
			TargetTitle: title,
			TargetPath:  path,
			GuestEmail:  row.GuestEmail,
			ClientIp:    row.ClientIP,
		})
	}

	return &blogcommentv1.ListStudioCommentsResponse{
		Comments:      items,
		NextPageToken: nextToken,
		TotalCount:    int64(total),
	}, nil
}
