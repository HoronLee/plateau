package data

import (
	"context"
	"errors"
	"fmt"
	"strings"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/post"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/profile"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/schema"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func socialLinksToProto(items []schema.SocialLinkItem) []*blogprofilev1.SocialLink {
	out := make([]*blogprofilev1.SocialLink, 0, len(items))
	for _, item := range items {
		out = append(out, &blogprofilev1.SocialLink{
			Platform: item.Platform,
			Uri:      item.URI,
			Label:    item.Label,
		})
	}
	return out
}

var socialLinksConverter = crudmapper.TypeConverter{
	SrcType: []schema.SocialLinkItem(nil),
	DstType: []*blogprofilev1.SocialLink(nil),
	Fn: func(source any) (any, error) {
		items, ok := source.([]schema.SocialLinkItem)
		if !ok {
			return nil, fmt.Errorf("social links source is %T", source)
		}
		return socialLinksToProto(items), nil
	},
}

func socialLinksFromProto(links []*blogprofilev1.SocialLink) []schema.SocialLinkItem {
	out := make([]schema.SocialLinkItem, 0, len(links))
	for _, link := range links {
		uri := strings.TrimSpace(link.GetUri())
		if uri == "" {
			continue
		}
		out = append(out, schema.SocialLinkItem{
			Platform: strings.TrimSpace(link.GetPlatform()),
			URI:      uri,
			Label:    strings.TrimSpace(link.GetLabel()),
		})
	}
	return out
}

func firstNonEmpty(values ...*string) string {
	for _, v := range values {
		if v != nil {
			if trimmed := strings.TrimSpace(*v); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func projectAuthor(row *entmodel.Profile, postCount int64) *blogprofilev1.Author {
	displayName := firstNonEmpty(
		row.DisplayNameOverride,
		row.OidcNickname,
		row.OidcName,
		row.OidcPreferredUsername,
	)
	if displayName == "" {
		displayName = row.Slug
	}
	avatarURI := firstNonEmpty(row.AvatarOverride, row.OidcPicture)
	bio := ""
	if row.Bio != nil {
		bio = *row.Bio
	}
	return &blogprofilev1.Author{
		UserId:      row.ID,
		Slug:        row.Slug,
		DisplayName: displayName,
		AvatarUri:   avatarURI,
		Bio:         bio,
		SocialLinks: socialLinksToProto(row.SocialLinks),
		PostCount:   postCount,
	}
}

func loadAuthorsByIDs(ctx context.Context, client *entmodel.Client, ownerIDs []string) (map[string]*blogprofilev1.Author, error) {
	authors := make(map[string]*blogprofilev1.Author, len(ownerIDs))
	if len(ownerIDs) == 0 {
		return authors, nil
	}
	profRows, err := client.Profile.Query().Where(profile.IDIn(ownerIDs...)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range profRows {
		authors[p.ID] = projectAuthor(p, 0)
	}
	return authors, nil
}

func resolveOwnerAuthor(authors map[string]*blogprofilev1.Author, ownerID string) *blogprofilev1.Author {
	if owner := authors[ownerID]; owner != nil {
		return owner
	}
	return &blogprofilev1.Author{UserId: ownerID, DisplayName: ownerID}
}

func publishedCountsByOwner(ctx context.Context, client *entmodel.Client) (map[string]int64, error) {
	rows, err := client.Post.Query().
		Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).
		Select(post.FieldOwnerID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.OwnerID]++
	}
	return counts, nil
}

type profileRepo struct {
	ent    *entmodel.Client
	mapper *crudmapper.ResourceMapper[*blogprofilev1.Profile, entmodel.Profile]
	clear  *entcrud.ClearHelper[*entmodel.ProfileMutation]
}

// NewProfileRepo constructs biz.ProfileRepo backed by ResourceMapper and ClearHelper.
func NewProfileRepo(data *Data) (biz.ProfileRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog profile repo: data is nil")
	}
	mapper, err := crudmapper.NewResourceMapper[*blogprofilev1.Profile, entmodel.Profile](
		crudmapper.WithConverters(socialLinksConverter),
		crudmapper.WithFieldMapping("ID", blogprofilev1.ProfileFields.UserId),
		crudmapper.WithPostToDTOHook(func(po *entmodel.Profile, dto *blogprofilev1.Profile) error {
			dto.OidcProfile = &userpb.UserProfile{
				Name:              po.OidcName,
				Nickname:          po.OidcNickname,
				PreferredUsername: po.OidcPreferredUsername,
				Picture:           po.OidcPicture,
			}
			dto.EffectiveAuthor = projectAuthor(po, 0)
			return nil
		}),
		crudmapper.WithResourceName(func(po *entmodel.Profile) (string, error) {
			return blogprofilev1.NewProfileName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Profile ResourceMapper: %w", err)
	}
	clear, err := entcrud.NewClearHelper[*entmodel.ProfileMutation]()
	if err != nil {
		return nil, fmt.Errorf("build Profile ClearHelper: %w", err)
	}
	return &profileRepo{ent: data.ent, mapper: mapper, clear: clear}, nil
}

func (r *profileRepo) projectProfile(row *entmodel.Profile, postCount int64) *blogprofilev1.Profile {
	dto := r.mapper.ToDTO(row)
	if dto.EffectiveAuthor != nil {
		dto.EffectiveAuthor.PostCount = postCount
	}
	return dto
}

func (r *profileRepo) uniqueSlug(ctx context.Context, base, excludeUserID string) (string, error) {
	candidate := base
	for attempt := 0; attempt < 10; attempt++ {
		q := r.ent.Profile.Query().Where(profile.SlugEQ(candidate))
		if excludeUserID != "" {
			q = q.Where(profile.IDNEQ(excludeUserID))
		}
		exists, err := q.Exist(ctx)
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", base, attempt+2)
	}
	return fmt.Sprintf("%s-%s", base, excludeUserID[:min(6, len(excludeUserID))]), nil
}

func (r *profileRepo) countPublishedByOwner(ctx context.Context, userID string) (int64, error) {
	count, err := r.ent.Post.Query().
		Where(post.OwnerIDEQ(userID), post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).
		Count(ctx)
	return int64(count), err
}

func (r *profileRepo) UpsertOIDCSnapshot(ctx context.Context, user *userpb.User, defaultSlug, etag string) (*blogprofilev1.Profile, error) {
	userID := user.GetUserId()
	oidcProf := user.GetProfile()

	existing, err := r.ent.Profile.Get(ctx, userID)
	if err != nil && !entmodel.IsNotFound(err) {
		return nil, fmt.Errorf("get profile %s: %w", userID, err)
	}

	if existing == nil {
		slug, err := r.uniqueSlug(ctx, defaultSlug, "")
		if err != nil {
			return nil, fmt.Errorf("allocate profile slug: %w", err)
		}
		create := r.ent.Profile.Create().
			SetID(userID).
			SetSlug(slug).
			SetEtag(etag)
		if oidcProf != nil {
			create.SetNillableOidcName(oidcProf.Name).
				SetNillableOidcNickname(oidcProf.Nickname).
				SetNillableOidcPreferredUsername(oidcProf.PreferredUsername).
				SetNillableOidcPicture(oidcProf.Picture)
		}
		created, createErr := create.Save(ctx)
		if createErr != nil {
			if entmodel.IsConstraintError(createErr) {
				row, getErr := r.ent.Profile.Get(ctx, userID)
				if getErr == nil {
					return r.projectProfile(row, 0), nil
				}
			}
			return nil, fmt.Errorf("create profile %s: %w", userID, createErr)
		}
		return r.projectProfile(created, 0), nil
	}

	upd := r.ent.Profile.UpdateOneID(userID)
	if oidcProf != nil {
		if oidcProf.Name != nil {
			upd.SetOidcName(*oidcProf.Name)
		} else {
			upd.ClearOidcName()
		}
		if oidcProf.Nickname != nil {
			upd.SetOidcNickname(*oidcProf.Nickname)
		} else {
			upd.ClearOidcNickname()
		}
		if oidcProf.PreferredUsername != nil {
			upd.SetOidcPreferredUsername(*oidcProf.PreferredUsername)
		} else {
			upd.ClearOidcPreferredUsername()
		}
		if oidcProf.Picture != nil {
			upd.SetOidcPicture(*oidcProf.Picture)
		} else {
			upd.ClearOidcPicture()
		}
	}
	updated, err := upd.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("refresh OIDC snapshot %s: %w", userID, err)
	}
	count, err := r.countPublishedByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	return r.projectProfile(updated, count), nil
}

func (r *profileRepo) GetProfile(ctx context.Context, userID string) (*blogprofilev1.Profile, error) {
	row, err := r.ent.Profile.Get(ctx, userID)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrUserProfileNotFound, err)
		}
		return nil, fmt.Errorf("get profile %s: %w", userID, err)
	}
	count, err := r.countPublishedByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	return r.projectProfile(row, count), nil
}

func (r *profileRepo) UpdateProfile(
	ctx context.Context,
	userID string,
	prepared *corecrud.PreparedUpdate[*blogprofilev1.Profile],
	slugOverride, newETag string,
) (*blogprofilev1.Profile, error) {
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Options().Etag

	var result *entmodel.Profile
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Profile.Get(ctx, userID)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrUserProfileNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}

		upd := tx.Profile.UpdateOneID(userID).SetEtag(newETag)
		if err := r.clear.Apply(res, mask, upd.Mutation()); err != nil {
			return err
		}
		for _, path := range mask.GetPaths() {
			switch path {
			case blogprofilev1.ProfileFields.Slug.String():
				if slugOverride != "" && slugOverride != current.Slug {
					exists, err := tx.Profile.Query().Where(profile.SlugEQ(slugOverride), profile.IDNEQ(userID)).Exist(ctx)
					if err != nil {
						return err
					}
					if exists {
						return biz.ErrSlugAlreadyExists
					}
					upd.SetSlug(slugOverride)
				}
			case blogprofilev1.ProfileFields.DisplayNameOverride.String():
				if res.DisplayNameOverride != nil {
					if v := strings.TrimSpace(res.GetDisplayNameOverride()); v != "" {
						upd.SetDisplayNameOverride(v)
					} else {
						upd.ClearDisplayNameOverride()
					}
				}
			case blogprofilev1.ProfileFields.AvatarOverride.String():
				if res.AvatarOverride != nil {
					if v := strings.TrimSpace(res.GetAvatarOverride()); v != "" {
						upd.SetAvatarOverride(v)
					} else {
						upd.ClearAvatarOverride()
					}
				}
			case blogprofilev1.ProfileFields.Bio.String():
				if res.Bio != nil {
					if v := strings.TrimSpace(res.GetBio()); v != "" {
						upd.SetBio(v)
					} else {
						upd.ClearBio()
					}
				}
			case blogprofilev1.ProfileFields.SocialLinks.String():
				upd.SetSocialLinks(socialLinksFromProto(res.GetSocialLinks()))
			}
		}

		saved, err := upd.Save(ctx)
		if err != nil {
			if entmodel.IsConstraintError(err) {
				return errors.Join(biz.ErrSlugAlreadyExists, err)
			}
			return err
		}
		result = saved
		return nil
	})
	if err != nil {
		return nil, err
	}
	count, err := r.countPublishedByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	return r.projectProfile(result, count), nil
}

func (r *profileRepo) ListAllSiteProfiles(ctx context.Context) ([]*blogsitev1.SiteUser, error) {
	rows, err := r.ent.Profile.Query().Order(entmodel.Asc(profile.FieldCreateTime)).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list site profiles: %w", err)
	}
	counts, err := publishedCountsByOwner(ctx, r.ent)
	if err != nil {
		return nil, err
	}
	out := make([]*blogsitev1.SiteUser, 0, len(rows))
	for _, row := range rows {
		out = append(out, &blogsitev1.SiteUser{
			Profile:    projectAuthor(row, counts[row.ID]),
			Role:       blogauthv1.BlogRole_BLOG_ROLE_READER,
			CreateTime: timestamppb.New(row.CreateTime),
		})
	}
	return out, nil
}

func (r *profileRepo) ListPublicAuthors(ctx context.Context, creatorUserIDs map[string]struct{}) ([]*blogprofilev1.Author, error) {
	rows, err := r.ent.Profile.Query().Order(entmodel.Asc(profile.FieldCreateTime)).All(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := publishedCountsByOwner(ctx, r.ent)
	if err != nil {
		return nil, err
	}
	out := make([]*blogprofilev1.Author, 0, len(rows))
	for _, row := range rows {
		count := counts[row.ID]
		_, isCreator := creatorUserIDs[row.ID]
		if count == 0 && !isCreator {
			continue
		}
		out = append(out, projectAuthor(row, count))
	}
	return out, nil
}

func (r *profileRepo) GetPublicAuthorBySlug(ctx context.Context, slug string, creatorUserIDs map[string]struct{}) (*blogprofilev1.Author, error) {
	row, err := r.ent.Profile.Query().Where(profile.SlugEQ(slug)).Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrNotFound, err)
		}
		return nil, err
	}
	count, err := r.countPublishedByOwner(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	_, isCreator := creatorUserIDs[row.ID]
	if count == 0 && !isCreator {
		return nil, biz.ErrNotFound
	}
	return projectAuthor(row, count), nil
}
