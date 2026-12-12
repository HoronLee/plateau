package biz

import (
	"context"
	"fmt"
	"strings"

	blogv1 "github.com/HoronLee/plateau/api/gen/go/plateau/blog/v1"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// LinkRepo persists structured friend link groups and cards.
type LinkRepo interface {
	CreateLinkGroup(ctx context.Context, id string, res *blogv1.LinkGroup, etag string) (*blogv1.LinkGroup, error)
	GetLinkGroup(ctx context.Context, id string) (*blogv1.LinkGroup, error)
	ListLinkGroups(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.LinkGroup], error)
	UpdateLinkGroup(ctx context.Context, id string, prepared corecrud.PreparedUpdate[*blogv1.LinkGroup], newETag string) (*blogv1.LinkGroup, error)
	DeleteLinkGroup(ctx context.Context, id, expectedETag string) error

	CreateFriendLink(ctx context.Context, id, groupID string, res *blogv1.FriendLink, etag string) (*blogv1.FriendLink, error)
	GetFriendLink(ctx context.Context, id string) (*blogv1.FriendLink, error)
	ListFriendLinks(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.FriendLink], error)
	UpdateFriendLink(ctx context.Context, id string, prepared corecrud.PreparedUpdate[*blogv1.FriendLink], groupID *string, newETag string) (*blogv1.FriendLink, error)
	DeleteFriendLink(ctx context.Context, id, expectedETag string) error

	ListPublicLinkGroups(ctx context.Context) ([]*blogv1.PublicLinkGroup, error)
}

// LinkUsecase coordinates LinkGroup and FriendLink CRUD plus aggregated public /links metadata.
type LinkUsecase struct {
	siteID      string
	externalURL string
	siteRepo    SiteRepo
	repo        LinkRepo
}

// NewLinkUsecase constructs LinkUsecase.
func NewLinkUsecase(
	appCfg *bootstrapv1.App,
	siteRepo SiteRepo,
	repo LinkRepo,
) (*LinkUsecase, error) {
	if siteRepo == nil || repo == nil {
		return nil, fmt.Errorf("blog link usecase: dependency is nil")
	}
	ext := ""
	if appCfg != nil {
		ext = strings.TrimRight(strings.TrimSpace(appCfg.GetExternalUrl()), "/")
	}
	return &LinkUsecase{
		siteID:      DefaultSiteID,
		externalURL: ext,
		siteRepo:    siteRepo,
		repo:        repo,
	}, nil
}

func (uc *LinkUsecase) CreateLinkGroup(
	ctx context.Context,
	name blogv1.LinkGroupName,
	prepared corecrud.PreparedCreate[*blogv1.LinkGroup],
) (*blogv1.LinkGroup, error) {
	res := prepared.Resource()
	if strings.TrimSpace(res.GetTitle()) == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalidArgument)
	}
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateLinkGroup(ctx, name.LinkGroup, res, etag)
}

func (uc *LinkUsecase) GetLinkGroup(ctx context.Context, name blogv1.LinkGroupName) (*blogv1.LinkGroup, error) {
	return uc.repo.GetLinkGroup(ctx, name.LinkGroup)
}

func (uc *LinkUsecase) ListLinkGroups(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.LinkGroup], error) {
	return uc.repo.ListLinkGroups(ctx, query)
}

func (uc *LinkUsecase) UpdateLinkGroup(
	ctx context.Context,
	name blogv1.LinkGroupName,
	prepared corecrud.PreparedUpdate[*blogv1.LinkGroup],
) (*blogv1.LinkGroup, error) {
	res := prepared.Resource()
	if prepared.Has(blogv1.LinkGroupUpdateFields.Title) && strings.TrimSpace(res.GetTitle()) == "" {
		return nil, fmt.Errorf("%w: title cannot be empty", ErrInvalidArgument)
	}
	newETag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateLinkGroup(ctx, name.LinkGroup, prepared, newETag)
}

func (uc *LinkUsecase) DeleteLinkGroup(ctx context.Context, name blogv1.LinkGroupName, expectedETag string) error {
	return uc.repo.DeleteLinkGroup(ctx, name.LinkGroup, strings.TrimSpace(expectedETag))
}

func parseLinkGroupID(ref string) (string, error) {
	parsed, err := blogv1.ParseLinkGroupName(strings.TrimSpace(ref))
	if err != nil {
		return "", err
	}
	return parsed.LinkGroup, nil
}

func (uc *LinkUsecase) CreateFriendLink(
	ctx context.Context,
	name blogv1.FriendLinkName,
	prepared corecrud.PreparedCreate[*blogv1.FriendLink],
) (*blogv1.FriendLink, error) {
	res := prepared.Resource()
	if strings.TrimSpace(res.GetTitle()) == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalidArgument)
	}
	if strings.TrimSpace(res.GetSiteUri()) == "" {
		return nil, fmt.Errorf("%w: site_uri is required", ErrInvalidArgument)
	}
	groupID, err := parseLinkGroupID(res.GetGroup())
	if err != nil {
		return nil, err
	}
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateFriendLink(ctx, name.FriendLink, groupID, res, etag)
}

func (uc *LinkUsecase) GetFriendLink(ctx context.Context, name blogv1.FriendLinkName) (*blogv1.FriendLink, error) {
	return uc.repo.GetFriendLink(ctx, name.FriendLink)
}

func (uc *LinkUsecase) ListFriendLinks(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.FriendLink], error) {
	return uc.repo.ListFriendLinks(ctx, query)
}

func (uc *LinkUsecase) UpdateFriendLink(
	ctx context.Context,
	name blogv1.FriendLinkName,
	prepared corecrud.PreparedUpdate[*blogv1.FriendLink],
) (*blogv1.FriendLink, error) {
	res := prepared.Resource()
	if prepared.Has(blogv1.FriendLinkUpdateFields.Title) && strings.TrimSpace(res.GetTitle()) == "" {
		return nil, fmt.Errorf("%w: title cannot be empty", ErrInvalidArgument)
	}
	if prepared.Has(blogv1.FriendLinkUpdateFields.SiteUri) && strings.TrimSpace(res.GetSiteUri()) == "" {
		return nil, fmt.Errorf("%w: site_uri cannot be empty", ErrInvalidArgument)
	}

	var groupID *string
	if prepared.Has(blogv1.FriendLinkUpdateFields.Group) {
		gid, err := parseLinkGroupID(res.GetGroup())
		if err != nil {
			return nil, err
		}
		groupID = &gid
	}

	newETag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateFriendLink(ctx, name.FriendLink, prepared, groupID, newETag)
}

func (uc *LinkUsecase) DeleteFriendLink(ctx context.Context, name blogv1.FriendLinkName, expectedETag string) error {
	return uc.repo.DeleteFriendLink(ctx, name.FriendLink, strings.TrimSpace(expectedETag))
}

func (uc *LinkUsecase) ListPublicLinks(ctx context.Context) (*blogv1.ListPublicLinksResponse, error) {
	groups, err := uc.repo.ListPublicLinkGroups(ctx)
	if err != nil {
		return nil, err
	}
	site, err := uc.siteRepo.GetSite(ctx, uc.siteID)
	if err != nil {
		return nil, err
	}

	title := site.GetTitle()
	desc := site.GetSubtitle()
	if desc == "" {
		desc = site.GetDescription()
	}
	siteURI := uc.externalURL
	feedURI := "/atom.xml"
	if siteURI != "" {
		feedURI = siteURI + "/atom.xml"
	}
	iconURI := site.GetFaviconUri()
	if iconURI == "" {
		iconURI = site.GetLogoUri()
	}
	avatarURI := site.GetLogoUri()
	if avatarURI == "" {
		avatarURI = iconURI
	}

	myFeed := &blogv1.FriendLink{
		Title:       &title,
		Sitenick:    &title,
		Description: &desc,
		SiteUri:     &siteURI,
		FeedUri:     &feedURI,
		IconUri:     &iconURI,
		AvatarUri:   &avatarURI,
		Archs:       []string{"Nuxt", "Go", "Plateau"},
	}
	return &blogv1.ListPublicLinksResponse{
		Groups: groups,
		MyFeed: myFeed,
	}, nil
}
