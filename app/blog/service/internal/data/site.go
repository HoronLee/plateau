package data

import (
	"context"
	"fmt"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/page"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/post"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
)

type siteRepo struct {
	ent    *entmodel.Client
	mapper *crudmapper.ResourceMapper[*blogv1.Site, entmodel.SiteSetting]
	clear  *entcrud.ClearHelper
}

// NewSiteRepo constructs biz.SiteRepo backed by ResourceMapper and ClearHelper.
func NewSiteRepo(data *Data) (biz.SiteRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog site repo: data is nil")
	}
	mapper, err := crudmapper.NewResourceMapper[*blogv1.Site, entmodel.SiteSetting](
		crudmapper.WithConverters(socialLinksConverter),
		crudmapper.WithFieldMapping("ID", blogv1.SiteFields.SiteId),
		crudmapper.WithFieldMapping("LogoURI", blogv1.SiteFields.LogoUri),
		crudmapper.WithFieldMapping("FaviconURI", blogv1.SiteFields.FaviconUri),
		crudmapper.WithResourceName(func(po *entmodel.SiteSetting) (string, error) {
			return blogv1.NewSiteName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Site ResourceMapper: %w", err)
	}
	clear, err := entcrud.NewClearHelper(
		entcrud.ClearValue(blogv1.SiteUpdateFields.Subtitle, ""),
		entcrud.ClearValue(blogv1.SiteUpdateFields.Description, ""),
		entcrud.ClearValue(blogv1.SiteUpdateFields.LogoUri, ""),
		entcrud.ClearValue(blogv1.SiteUpdateFields.FaviconUri, ""),
		entcrud.ClearValue(blogv1.SiteUpdateFields.Announcement, ""),
		entcrud.ClearValue(blogv1.SiteUpdateFields.FooterText, ""),
		entcrud.ClearValue(blogv1.SiteUpdateFields.AllowAnonymousComment, true),
	)
	if err != nil {
		return nil, fmt.Errorf("build Site ClearHelper: %w", err)
	}
	return &siteRepo{ent: data.ent, mapper: mapper, clear: clear}, nil
}

func (r *siteRepo) ensureSiteSettings(ctx context.Context, siteID string) (*entmodel.SiteSetting, error) {
	row, err := r.ent.SiteSetting.Get(ctx, siteID)
	if err == nil {
		return row, nil
	}
	if !entmodel.IsNotFound(err) {
		return nil, fmt.Errorf("get site settings %s: %w", siteID, err)
	}
	etag, err := biz.NewETag()
	if err != nil {
		return nil, err
	}
	created, createErr := r.ent.SiteSetting.Create().
		SetID(siteID).
		SetTitle("Plateau Blog").
		SetSubtitle("Engineering & Architecture Insights").
		SetDescription("Official technical publication powered by Plateau.").
		SetFooterText("© Plateau Engineering").
		SetEtag(etag).
		Save(ctx)
	if createErr != nil {
		if entmodel.IsConstraintError(createErr) {
			return r.ent.SiteSetting.Get(ctx, siteID)
		}
		return nil, fmt.Errorf("seed default site settings: %w", createErr)
	}
	return created, nil
}

func (r *siteRepo) GetSite(ctx context.Context, siteID string) (*blogv1.Site, error) {
	row, err := r.ensureSiteSettings(ctx, siteID)
	if err != nil {
		return nil, err
	}
	return r.mapper.ToDTO(row), nil
}

func (r *siteRepo) UpdateSite(ctx context.Context, siteID string, prepared corecrud.PreparedUpdate[*blogv1.Site], newETag string) (*blogv1.Site, error) {
	if _, err := r.ensureSiteSettings(ctx, siteID); err != nil {
		return nil, err
	}
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Etag()

	var updated *entmodel.SiteSetting
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.SiteSetting.Get(ctx, siteID)
		if err != nil {
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		upd := tx.SiteSetting.UpdateOneID(siteID).SetEtag(newETag)
		if err := r.clear.Apply(res, mask, upd.Mutation()); err != nil {
			return err
		}
		for _, path := range mask.GetPaths() {
			switch path {
			case blogv1.SiteFields.Title.String():
				if res.Title != nil {
					upd.SetTitle(res.GetTitle())
				}
			case blogv1.SiteFields.Subtitle.String():
				if res.Subtitle != nil {
					upd.SetSubtitle(res.GetSubtitle())
				}
			case blogv1.SiteFields.Description.String():
				if res.Description != nil {
					upd.SetDescription(res.GetDescription())
				}
			case blogv1.SiteFields.LogoUri.String():
				if res.LogoUri != nil {
					upd.SetLogoURI(res.GetLogoUri())
				}
			case blogv1.SiteFields.FaviconUri.String():
				if res.FaviconUri != nil {
					upd.SetFaviconURI(res.GetFaviconUri())
				}
			case blogv1.SiteFields.Announcement.String():
				if res.Announcement != nil {
					upd.SetAnnouncement(res.GetAnnouncement())
				}
			case blogv1.SiteFields.FooterText.String():
				if res.FooterText != nil {
					upd.SetFooterText(res.GetFooterText())
				}
			case blogv1.SiteFields.SocialLinks.String():
				upd.SetSocialLinks(socialLinksFromProto(res.GetSocialLinks()))
			case blogv1.SiteFields.AllowAnonymousComment.String():
				if res.AllowAnonymousComment != nil {
					upd.SetAllowAnonymousComment(res.GetAllowAnonymousComment())
				}
			}
		}
		saved, err := upd.Save(ctx)
		if err != nil {
			return err
		}
		updated = saved
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.ToDTO(updated), nil
}

func (r *siteRepo) CountPublicStats(ctx context.Context) (biz.PublicSiteStats, error) {
	rows, err := r.ent.Post.Query().
		Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).
		Select(post.FieldWordCount, post.FieldPublishTime, post.FieldCreateTime, post.FieldUpdateTime).
		All(ctx)
	if err != nil {
		return biz.PublicSiteStats{}, err
	}
	var stats biz.PublicSiteStats
	stats.Posts = int64(len(rows))
	for _, row := range rows {
		stats.TotalWordCount += int64(row.WordCount)
		ts := row.CreateTime
		if row.PublishTime != nil {
			ts = *row.PublishTime
		}
		if stats.EstablishedTime == nil || ts.Before(*stats.EstablishedTime) {
			earliest := ts
			stats.EstablishedTime = &earliest
		}
		if stats.LastUpdatedTime == nil || row.UpdateTime.After(*stats.LastUpdatedTime) {
			latest := row.UpdateTime
			stats.LastUpdatedTime = &latest
		}
	}
	latestPage, err := r.ent.Page.Query().
		Where(page.StatusEQ(biz.PageStatusPublished)).
		Order(entmodel.Desc(page.FieldUpdateTime)).
		Select(page.FieldUpdateTime).
		First(ctx)
	if err != nil && !entmodel.IsNotFound(err) {
		return biz.PublicSiteStats{}, err
	}
	if latestPage != nil && (stats.LastUpdatedTime == nil || latestPage.UpdateTime.After(*stats.LastUpdatedTime)) {
		latest := latestPage.UpdateTime
		stats.LastUpdatedTime = &latest
	}
	cats, err := r.ent.Category.Query().Count(ctx)
	if err != nil {
		return biz.PublicSiteStats{}, err
	}
	tags, err := r.ent.Tag.Query().Count(ctx)
	if err != nil {
		return biz.PublicSiteStats{}, err
	}
	stats.Categories = int64(cats)
	stats.Tags = int64(tags)
	return stats, nil
}
