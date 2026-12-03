package service

import (
	"context"
	"errors"
	"fmt"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// LinkService adapts plateau.blog.v1.LinkServiceServer to biz.LinkUsecase.
type LinkService struct {
	blogv1.UnimplementedLinkServiceServer
	uc        *biz.LinkUsecase
	groupPlan *corecrud.ResourcePlan[*blogv1.LinkGroup]
	linkPlan  *corecrud.ResourcePlan[*blogv1.FriendLink]
}

// NewLinkService constructs LinkService.
func NewLinkService(uc *biz.LinkUsecase) (*LinkService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog link service: usecase is nil")
	}
	return &LinkService{
		uc:        uc,
		groupPlan: corecrud.MustBuildResourcePlan[*blogv1.LinkGroup](blogv1.LinkGroupCRUDDescriptor()),
		linkPlan:  corecrud.MustBuildResourcePlan[*blogv1.FriendLink](blogv1.FriendLinkCRUDDescriptor()),
	}, nil
}

func (s *LinkService) CreateLinkGroup(ctx context.Context, req *blogv1.CreateLinkGroupRequest) (*blogv1.LinkGroup, error) {
	if req.GetLinkGroup() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "link_group is required")
	}
	groupID, err := resolveResourceID(req.GetLinkGroupId())
	if err != nil {
		return nil, err
	}
	name := blogv1.NewLinkGroupName(groupID)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.groupPlan.PrepareCreate(req.GetLinkGroup())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateLinkGroup(ctx, name, prepared)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	return s.groupPlan.ToResponse(created)
}

func (s *LinkService) GetLinkGroup(ctx context.Context, req *blogv1.GetLinkGroupRequest) (*blogv1.LinkGroup, error) {
	name, err := blogv1.ParseLinkGroupName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetLinkGroup(ctx, name)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	return s.groupPlan.ToResponse(res)
}

func (s *LinkService) ListLinkGroups(ctx context.Context, req *blogv1.ListLinkGroupsRequest) (*blogv1.ListLinkGroupsResponse, error) {
	query, err := s.groupPlan.PrepareList(corecrud.ListInput{
		Collection:   "linkGroups",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListLinkGroups(ctx, query)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	items, err := s.groupPlan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &blogv1.ListLinkGroupsResponse{
		LinkGroups:    items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *LinkService) UpdateLinkGroup(ctx context.Context, req *blogv1.UpdateLinkGroupRequest) (*blogv1.LinkGroup, error) {
	if req.GetLinkGroup() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "link_group is required")
	}
	name, err := blogv1.ParseLinkGroupName(req.GetLinkGroup().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.groupPlan.PrepareUpdate(req.GetLinkGroup(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateLinkGroup(ctx, name, prepared)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	return s.groupPlan.ToResponse(updated)
}

func (s *LinkService) DeleteLinkGroup(ctx context.Context, req *blogv1.DeleteLinkGroupRequest) (*emptypb.Empty, error) {
	name, err := blogv1.ParseLinkGroupName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteLinkGroup(ctx, name, req.GetEtag()); err != nil {
		return nil, linkError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *LinkService) CreateFriendLink(ctx context.Context, req *blogv1.CreateFriendLinkRequest) (*blogv1.FriendLink, error) {
	if req.GetFriendLink() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "friend_link is required")
	}
	linkID, err := resolveResourceID(req.GetFriendLinkId())
	if err != nil {
		return nil, err
	}
	name := blogv1.NewFriendLinkName(linkID)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.linkPlan.PrepareCreate(req.GetFriendLink())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateFriendLink(ctx, name, prepared)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	return s.linkPlan.ToResponse(created)
}

func (s *LinkService) GetFriendLink(ctx context.Context, req *blogv1.GetFriendLinkRequest) (*blogv1.FriendLink, error) {
	name, err := blogv1.ParseFriendLinkName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetFriendLink(ctx, name)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	return s.linkPlan.ToResponse(res)
}

func (s *LinkService) ListFriendLinks(ctx context.Context, req *blogv1.ListFriendLinksRequest) (*blogv1.ListFriendLinksResponse, error) {
	query, err := s.linkPlan.PrepareList(corecrud.ListInput{
		Collection:   "friendLinks",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListFriendLinks(ctx, query)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	items, err := s.linkPlan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &blogv1.ListFriendLinksResponse{
		FriendLinks:   items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *LinkService) UpdateFriendLink(ctx context.Context, req *blogv1.UpdateFriendLinkRequest) (*blogv1.FriendLink, error) {
	if req.GetFriendLink() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "friend_link is required")
	}
	name, err := blogv1.ParseFriendLinkName(req.GetFriendLink().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.linkPlan.PrepareUpdate(req.GetFriendLink(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateFriendLink(ctx, name, prepared)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	return s.linkPlan.ToResponse(updated)
}

func (s *LinkService) DeleteFriendLink(ctx context.Context, req *blogv1.DeleteFriendLinkRequest) (*emptypb.Empty, error) {
	name, err := blogv1.ParseFriendLinkName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteFriendLink(ctx, name, req.GetEtag()); err != nil {
		return nil, linkError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *LinkService) ListPublicLinks(ctx context.Context, _ *blogv1.ListPublicLinksRequest) (*blogv1.ListPublicLinksResponse, error) {
	res, err := s.uc.ListPublicLinks(ctx)
	if err != nil {
		return nil, linkError(ctx, err)
	}
	for _, group := range res.GetGroups() {
		if group.GetGroup() != nil {
			cleanGroup, err := s.groupPlan.ToResponse(group.GetGroup())
			if err != nil {
				return nil, err
			}
			group.Group = cleanGroup
		}
		if len(group.GetEntries()) > 0 {
			cleanEntries, err := s.linkPlan.ToResponses(group.GetEntries())
			if err != nil {
				return nil, err
			}
			group.Entries = cleanEntries
		}
	}
	return res, nil
}

func linkError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrGroupNotFound):
		return blogv1.ErrorLinkErrorReasonGroupNotFound("link group not found").WithCause(err)
	case errors.Is(err, biz.ErrLinkNotFound):
		return blogv1.ErrorLinkErrorReasonLinkNotFound("friend link not found").WithCause(err)
	case errors.Is(err, biz.ErrGroupNotEmpty):
		return blogv1.ErrorLinkErrorReasonGroupNotEmpty("cannot delete link group while it still contains friend links").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorLinkErrorReasonEtagMismatch("link resource was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
