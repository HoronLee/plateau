package data

import (
	"context"
	"errors"
	"fmt"
	"strings"

	bloglinkv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/link/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/friendlink"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/linkgroup"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
)

var (
	listLinkGroupsScope  = []byte("blog.link_groups.v1")
	listFriendLinksScope = []byte("blog.friend_links.v1")
)

type linkRepo struct {
	ent             *entmodel.Client
	groupListFields *entcrud.ListFields[*entmodel.LinkGroup]
	groupMapper     *crudmapper.ResourceMapper[*bloglinkv1.LinkGroup, entmodel.LinkGroup]
	groupClear      *entcrud.ClearHelper[*entmodel.LinkGroupMutation]

	linkListFields *entcrud.ListFields[*entmodel.FriendLink]
	linkMapper     *crudmapper.ResourceMapper[*bloglinkv1.FriendLink, entmodel.FriendLink]
	linkClear      *entcrud.ClearHelper[*entmodel.FriendLinkMutation]
}

// NewLinkRepo constructs biz.LinkRepo backed by ListFields, ResourceMapper, and ClearHelper.
func NewLinkRepo(data *Data) (biz.LinkRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog link repo: data is nil")
	}

	groupListFields, err := entcrud.NewListFields[*entmodel.LinkGroup](
		entcrud.Columns(linkgroup.ValidColumn),
		entcrud.Bind(bloglinkv1.LinkGroupFields.LinkGroupId, linkgroup.FieldID).Filter().Order(),
		entcrud.Bind(bloglinkv1.LinkGroupFields.Title, linkgroup.FieldTitle).Filter().Order(),
		entcrud.Bind(bloglinkv1.LinkGroupFields.SortOrder, linkgroup.FieldSortOrder).Filter().Order(),
		entcrud.Bind(bloglinkv1.LinkGroupFields.CreateTime, linkgroup.FieldCreateTime).Filter().Order(),
		entcrud.Bind(bloglinkv1.LinkGroupFields.UpdateTime, linkgroup.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(bloglinkv1.LinkGroupFields.SortOrder, corecrud.OrderAscending),
		entcrud.CursorKey[string](linkgroup.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build LinkGroup ListFields: %w", err)
	}
	groupMapper, err := crudmapper.NewResourceMapper[*bloglinkv1.LinkGroup, entmodel.LinkGroup](
		crudmapper.WithFieldMapping("ID", bloglinkv1.LinkGroupFields.LinkGroupId),
		crudmapper.WithResourceName(func(po *entmodel.LinkGroup) (string, error) {
			return bloglinkv1.NewLinkGroupName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build LinkGroup ResourceMapper: %w", err)
	}
	groupClear, err := entcrud.NewClearHelper(
		entcrud.ClearToValue[*entmodel.LinkGroupMutation](bloglinkv1.LinkGroupFields.Description, func(m *entmodel.LinkGroupMutation) error {
			m.SetDescription("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.LinkGroupMutation](bloglinkv1.LinkGroupFields.SortOrder, func(m *entmodel.LinkGroupMutation) error {
			m.SetSortOrder(0)
			return nil
		}),
		entcrud.ClearToValue[*entmodel.LinkGroupMutation](bloglinkv1.LinkGroupFields.RandomInGroup, func(m *entmodel.LinkGroupMutation) error {
			m.SetRandomInGroup(false)
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build LinkGroup ClearHelper: %w", err)
	}

	linkListFields, err := entcrud.NewListFields[*entmodel.FriendLink](
		entcrud.Columns(friendlink.ValidColumn),
		entcrud.Bind(bloglinkv1.FriendLinkFields.FriendLinkId, friendlink.FieldID).Filter().Order(),
		entcrud.Bind(bloglinkv1.FriendLinkFields.Group, friendlink.FieldGroupID).Filter().Order().
			WithQueryConverter(linkGroupQueryConverter).
			WithCursorConverter(linkGroupCursorConverter),
		entcrud.Bind(bloglinkv1.FriendLinkFields.Title, friendlink.FieldTitle).Filter().Order(),
		entcrud.Bind(bloglinkv1.FriendLinkFields.Author, friendlink.FieldAuthor).Filter().Order(),
		entcrud.Bind(bloglinkv1.FriendLinkFields.SortOrder, friendlink.FieldSortOrder).Filter().Order(),
		entcrud.Bind(bloglinkv1.FriendLinkFields.CreateTime, friendlink.FieldCreateTime).Filter().Order(),
		entcrud.Bind(bloglinkv1.FriendLinkFields.UpdateTime, friendlink.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(bloglinkv1.FriendLinkFields.SortOrder, corecrud.OrderAscending),
		entcrud.CursorKey[string](friendlink.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build FriendLink ListFields: %w", err)
	}
	linkMapper, err := crudmapper.NewResourceMapper[*bloglinkv1.FriendLink, entmodel.FriendLink](
		crudmapper.WithFieldMapping("ID", bloglinkv1.FriendLinkFields.FriendLinkId),
		crudmapper.WithFieldMapping("SiteURI", bloglinkv1.FriendLinkFields.SiteUri),
		crudmapper.WithFieldMapping("FeedURI", bloglinkv1.FriendLinkFields.FeedUri),
		crudmapper.WithFieldMapping("IconURI", bloglinkv1.FriendLinkFields.IconUri),
		crudmapper.WithFieldMapping("AvatarURI", bloglinkv1.FriendLinkFields.AvatarUri),
		crudmapper.WithPostToDTOHook(func(po *entmodel.FriendLink, dto *bloglinkv1.FriendLink) error {
			groupName, err := bloglinkv1.NewLinkGroupName(po.GroupID).Format()
			if err != nil {
				return err
			}
			dto.Group = &groupName
			return nil
		}),
		crudmapper.WithResourceName(func(po *entmodel.FriendLink) (string, error) {
			return bloglinkv1.NewFriendLinkName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build FriendLink ResourceMapper: %w", err)
	}
	linkClear, err := entcrud.NewClearHelper(
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.Author, func(m *entmodel.FriendLinkMutation) error {
			m.SetAuthor("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.Sitenick, func(m *entmodel.FriendLinkMutation) error {
			m.SetSitenick("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.Description, func(m *entmodel.FriendLinkMutation) error {
			m.SetDescription("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.FeedUri, func(m *entmodel.FriendLinkMutation) error {
			m.SetFeedURI("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.IconUri, func(m *entmodel.FriendLinkMutation) error {
			m.SetIconURI("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.AvatarUri, func(m *entmodel.FriendLinkMutation) error {
			m.SetAvatarURI("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.Archs, func(m *entmodel.FriendLinkMutation) error {
			m.SetArchs([]string{})
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.EstablishedDate, func(m *entmodel.FriendLinkMutation) error {
			m.SetEstablishedDate("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.Comment, func(m *entmodel.FriendLinkMutation) error {
			m.SetComment("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.ErrorNote, func(m *entmodel.FriendLinkMutation) error {
			m.SetErrorNote("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.FriendLinkMutation](bloglinkv1.FriendLinkFields.SortOrder, func(m *entmodel.FriendLinkMutation) error {
			m.SetSortOrder(0)
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build FriendLink ClearHelper: %w", err)
	}

	return &linkRepo{
		ent:             data.ent,
		groupListFields: groupListFields,
		groupMapper:     groupMapper,
		groupClear:      groupClear,
		linkListFields:  linkListFields,
		linkMapper:      linkMapper,
		linkClear:       linkClear,
	}, nil
}

func linkGroupQueryConverter(value corecrud.FilterValue) (any, error) {
	match, ok := value.StringMatch()
	if !ok || match.Kind() != corecrud.StringMatchExact {
		return nil, fmt.Errorf("group filter requires exact LinkGroup resource name string")
	}
	parsed, err := bloglinkv1.ParseLinkGroupName(strings.TrimSpace(match.Literal()))
	if err != nil {
		return nil, err
	}
	return parsed.LinkGroup, nil
}

func linkGroupCursorConverter(raw any) (any, error) {
	id, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("group cursor is %T, want string", raw)
	}
	return bloglinkv1.NewLinkGroupName(id).Format()
}

func (r *linkRepo) linkCountsByGroup(ctx context.Context) (map[string]int64, error) {
	rows, err := r.ent.FriendLink.Query().Select(friendlink.FieldGroupID).All(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[row.GroupID]++
	}
	return counts, nil
}

func (r *linkRepo) projectGroups(rows []*entmodel.LinkGroup, counts map[string]int64) []*bloglinkv1.LinkGroup {
	items := r.groupMapper.ToDTOs(rows)
	for i, dto := range items {
		dto.LinkCount = counts[rows[i].ID]
	}
	return items
}

func (r *linkRepo) CreateLinkGroup(ctx context.Context, id string, res *bloglinkv1.LinkGroup, etag string) (*bloglinkv1.LinkGroup, error) {
	saved, err := r.ent.LinkGroup.Create().
		SetID(id).
		SetTitle(strings.TrimSpace(res.GetTitle())).
		SetDescription(strings.TrimSpace(res.GetDescription())).
		SetSortOrder(res.GetSortOrder()).
		SetRandomInGroup(res.GetRandomInGroup()).
		SetEtag(etag).
		Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("create link group: %w", err)
	}
	return r.groupMapper.ToDTO(saved), nil
}

func (r *linkRepo) GetLinkGroup(ctx context.Context, id string) (*bloglinkv1.LinkGroup, error) {
	row, err := r.ent.LinkGroup.Get(ctx, id)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrGroupNotFound, err)
		}
		return nil, err
	}
	count, err := r.ent.FriendLink.Query().Where(friendlink.GroupIDEQ(id)).Count(ctx)
	if err != nil {
		return nil, err
	}
	dto := r.groupMapper.ToDTO(row)
	dto.LinkCount = int64(count)
	return dto, nil
}

func (r *linkRepo) ListLinkGroups(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*bloglinkv1.LinkGroup], error) {
	result, err := entcrud.List(ctx, r.ent.LinkGroup.Query(), query, r.groupListFields, listLinkGroupsScope)
	if err != nil {
		return corecrud.ListResult[*bloglinkv1.LinkGroup]{}, err
	}
	counts, err := r.linkCountsByGroup(ctx)
	if err != nil {
		return corecrud.ListResult[*bloglinkv1.LinkGroup]{}, err
	}
	return corecrud.NewListResult(query, r.projectGroups(result.Items(), counts), result.NextPageToken(), result.TotalSizePtr())
}

func (r *linkRepo) UpdateLinkGroup(ctx context.Context, id string, prepared *corecrud.PreparedUpdate[*bloglinkv1.LinkGroup], newETag string) (*bloglinkv1.LinkGroup, error) {
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Options().Etag

	var updated *entmodel.LinkGroup
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.LinkGroup.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrGroupNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		builder := tx.LinkGroup.UpdateOneID(id).SetEtag(newETag)
		if err := r.groupClear.Apply(res, mask, builder.Mutation()); err != nil {
			return err
		}
		for _, path := range mask.GetPaths() {
			switch path {
			case bloglinkv1.LinkGroupFields.Title.String():
				if res.Title != nil {
					builder.SetTitle(strings.TrimSpace(res.GetTitle()))
				}
			case bloglinkv1.LinkGroupFields.Description.String():
				if res.Description != nil {
					builder.SetDescription(strings.TrimSpace(res.GetDescription()))
				}
			case bloglinkv1.LinkGroupFields.SortOrder.String():
				if res.SortOrder != nil {
					builder.SetSortOrder(res.GetSortOrder())
				}
			case bloglinkv1.LinkGroupFields.RandomInGroup.String():
				if res.RandomInGroup != nil {
					builder.SetRandomInGroup(res.GetRandomInGroup())
				}
			}
		}
		saved, err := builder.Save(ctx)
		if err != nil {
			return err
		}
		updated = saved
		return nil
	})
	if err != nil {
		return nil, err
	}
	count, err := r.ent.FriendLink.Query().Where(friendlink.GroupIDEQ(id)).Count(ctx)
	if err != nil {
		return nil, err
	}
	dto := r.groupMapper.ToDTO(updated)
	dto.LinkCount = int64(count)
	return dto, nil
}

func (r *linkRepo) DeleteLinkGroup(ctx context.Context, id, expectedETag string) error {
	return entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.LinkGroup.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrGroupNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		notEmpty, err := tx.FriendLink.Query().Where(friendlink.GroupIDEQ(id)).Exist(ctx)
		if err != nil {
			return err
		}
		if notEmpty {
			return biz.ErrGroupNotEmpty
		}
		return tx.LinkGroup.DeleteOneID(id).Exec(ctx)
	})
}

func cleanArchs(archs []string) []string {
	out := make([]string, 0, len(archs))
	for _, a := range archs {
		if trimmed := strings.TrimSpace(a); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func ensureGroupExists(ctx context.Context, tx *entmodel.Tx, groupID string) error {
	exists, err := tx.LinkGroup.Query().Where(linkgroup.IDEQ(groupID)).Exist(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return biz.ErrGroupNotFound
	}
	return nil
}

func (r *linkRepo) CreateFriendLink(ctx context.Context, id, groupID string, res *bloglinkv1.FriendLink, etag string) (*bloglinkv1.FriendLink, error) {
	var saved *entmodel.FriendLink
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		if err := ensureGroupExists(ctx, tx, groupID); err != nil {
			return err
		}
		created, err := tx.FriendLink.Create().
			SetID(id).
			SetGroupID(groupID).
			SetAuthor(strings.TrimSpace(res.GetAuthor())).
			SetSitenick(strings.TrimSpace(res.GetSitenick())).
			SetTitle(strings.TrimSpace(res.GetTitle())).
			SetDescription(strings.TrimSpace(res.GetDescription())).
			SetSiteURI(strings.TrimSpace(res.GetSiteUri())).
			SetFeedURI(strings.TrimSpace(res.GetFeedUri())).
			SetIconURI(strings.TrimSpace(res.GetIconUri())).
			SetAvatarURI(strings.TrimSpace(res.GetAvatarUri())).
			SetArchs(cleanArchs(res.GetArchs())).
			SetEstablishedDate(strings.TrimSpace(res.GetEstablishedDate())).
			SetComment(strings.TrimSpace(res.GetComment())).
			SetErrorNote(strings.TrimSpace(res.GetErrorNote())).
			SetSortOrder(res.GetSortOrder()).
			SetEtag(etag).
			Save(ctx)
		if err != nil {
			return err
		}
		saved = created
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r.linkMapper.ToDTO(saved), nil
}

func (r *linkRepo) GetFriendLink(ctx context.Context, id string) (*bloglinkv1.FriendLink, error) {
	row, err := r.ent.FriendLink.Get(ctx, id)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrLinkNotFound, err)
		}
		return nil, err
	}
	return r.linkMapper.ToDTO(row), nil
}

func (r *linkRepo) ListFriendLinks(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*bloglinkv1.FriendLink], error) {
	result, err := entcrud.List(ctx, r.ent.FriendLink.Query(), query, r.linkListFields, listFriendLinksScope)
	if err != nil {
		return corecrud.ListResult[*bloglinkv1.FriendLink]{}, err
	}
	return corecrud.NewListResult(query, r.linkMapper.ToDTOs(result.Items()), result.NextPageToken(), result.TotalSizePtr())
}

func (r *linkRepo) UpdateFriendLink(
	ctx context.Context,
	id string,
	prepared *corecrud.PreparedUpdate[*bloglinkv1.FriendLink],
	groupID *string,
	newETag string,
) (*bloglinkv1.FriendLink, error) {
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Options().Etag

	var updated *entmodel.FriendLink
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.FriendLink.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrLinkNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		if groupID != nil {
			if err := ensureGroupExists(ctx, tx, *groupID); err != nil {
				return err
			}
		}

		builder := tx.FriendLink.UpdateOneID(id).SetEtag(newETag)
		if err := r.linkClear.Apply(res, mask, builder.Mutation()); err != nil {
			return err
		}
		for _, path := range mask.GetPaths() {
			switch path {
			case bloglinkv1.FriendLinkFields.Group.String():
				if groupID != nil {
					builder.SetGroupID(*groupID)
				}
			case bloglinkv1.FriendLinkFields.Author.String():
				if res.Author != nil {
					builder.SetAuthor(strings.TrimSpace(res.GetAuthor()))
				}
			case bloglinkv1.FriendLinkFields.Sitenick.String():
				if res.Sitenick != nil {
					builder.SetSitenick(strings.TrimSpace(res.GetSitenick()))
				}
			case bloglinkv1.FriendLinkFields.Title.String():
				if res.Title != nil {
					builder.SetTitle(strings.TrimSpace(res.GetTitle()))
				}
			case bloglinkv1.FriendLinkFields.Description.String():
				if res.Description != nil {
					builder.SetDescription(strings.TrimSpace(res.GetDescription()))
				}
			case bloglinkv1.FriendLinkFields.SiteUri.String():
				if res.SiteUri != nil {
					builder.SetSiteURI(strings.TrimSpace(res.GetSiteUri()))
				}
			case bloglinkv1.FriendLinkFields.FeedUri.String():
				if res.FeedUri != nil {
					builder.SetFeedURI(strings.TrimSpace(res.GetFeedUri()))
				}
			case bloglinkv1.FriendLinkFields.IconUri.String():
				if res.IconUri != nil {
					builder.SetIconURI(strings.TrimSpace(res.GetIconUri()))
				}
			case bloglinkv1.FriendLinkFields.AvatarUri.String():
				if res.AvatarUri != nil {
					builder.SetAvatarURI(strings.TrimSpace(res.GetAvatarUri()))
				}
			case bloglinkv1.FriendLinkFields.Archs.String():
				builder.SetArchs(cleanArchs(res.GetArchs()))
			case bloglinkv1.FriendLinkFields.EstablishedDate.String():
				if res.EstablishedDate != nil {
					builder.SetEstablishedDate(strings.TrimSpace(res.GetEstablishedDate()))
				}
			case bloglinkv1.FriendLinkFields.Comment.String():
				if res.Comment != nil {
					builder.SetComment(strings.TrimSpace(res.GetComment()))
				}
			case bloglinkv1.FriendLinkFields.ErrorNote.String():
				if res.ErrorNote != nil {
					builder.SetErrorNote(strings.TrimSpace(res.GetErrorNote()))
				}
			case bloglinkv1.FriendLinkFields.SortOrder.String():
				if res.SortOrder != nil {
					builder.SetSortOrder(res.GetSortOrder())
				}
			}
		}

		saved, err := builder.Save(ctx)
		if err != nil {
			return err
		}
		updated = saved
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r.linkMapper.ToDTO(updated), nil
}

func (r *linkRepo) DeleteFriendLink(ctx context.Context, id, expectedETag string) error {
	return entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.FriendLink.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrLinkNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		return tx.FriendLink.DeleteOneID(id).Exec(ctx)
	})
}

func (r *linkRepo) ListPublicLinkGroups(ctx context.Context) ([]*bloglinkv1.PublicLinkGroup, error) {
	groupRows, err := r.ent.LinkGroup.Query().
		Order(entmodel.Asc(linkgroup.FieldSortOrder), entmodel.Asc(linkgroup.FieldCreateTime)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(groupRows) == 0 {
		return nil, nil
	}

	linkRows, err := r.ent.FriendLink.Query().
		Order(entmodel.Asc(friendlink.FieldSortOrder), entmodel.Asc(friendlink.FieldCreateTime)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	byGroup := make(map[string][]*bloglinkv1.FriendLink, len(groupRows))
	for _, row := range linkRows {
		byGroup[row.GroupID] = append(byGroup[row.GroupID], r.linkMapper.ToDTO(row))
	}

	out := make([]*bloglinkv1.PublicLinkGroup, 0, len(groupRows))
	for _, gRow := range groupRows {
		entries := byGroup[gRow.ID]
		gDTO := r.groupMapper.ToDTO(gRow)
		gDTO.LinkCount = int64(len(entries))
		out = append(out, &bloglinkv1.PublicLinkGroup{
			Group:   gDTO,
			Entries: entries,
		})
	}
	return out, nil
}
