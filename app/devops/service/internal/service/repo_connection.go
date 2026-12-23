package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// RepoConnectionService adapts plateau.devops.v1.RepoConnectionServiceServer to biz.RepoConnectionUsecase.
type RepoConnectionService struct {
	devopsv1.UnimplementedRepoConnectionServiceServer
	uc   *biz.RepoConnectionUsecase
	plan *corecrud.ResourcePlan[*devopsv1.RepoConnection]
}

// NewRepoConnectionService constructs RepoConnectionService with a precompiled CRUD ResourcePlan.
func NewRepoConnectionService(uc *biz.RepoConnectionUsecase) (*RepoConnectionService, error) {
	if uc == nil {
		return nil, fmt.Errorf("devops repo connection service: usecase is nil")
	}
	return &RepoConnectionService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*devopsv1.RepoConnection](devopsv1.RepoConnectionCRUDDescriptor()),
	}, nil
}

func (s *RepoConnectionService) CreateRepoConnection(ctx context.Context, req *devopsv1.CreateRepoConnectionRequest) (*devopsv1.RepoConnection, error) {
	if req.GetRepoConnection() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "repo_connection is required")
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	rawID := req.GetRepoConnectionId()
	if rawID != "" {
		if err := biz.ValidateResourceID(rawID, "repo_connection"); err != nil {
			return nil, repoConnectionError(ctx, err)
		}
	}
	connName := devopsv1.NewRepoConnectionName(projName.Project, rawID)
	prepared, err := s.plan.PrepareCreate(req.GetRepoConnection())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateRepoConnection(ctx, connName, prepared)
	if err != nil {
		return nil, repoConnectionError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *RepoConnectionService) GetRepoConnection(ctx context.Context, req *devopsv1.GetRepoConnectionRequest) (*devopsv1.RepoConnection, error) {
	connName, err := devopsv1.ParseRepoConnectionName(req.GetName())
	if err != nil {
		return nil, err
	}
	conn, err := s.uc.GetRepoConnection(ctx, connName)
	if err != nil {
		return nil, repoConnectionError(ctx, err)
	}
	return s.plan.ToResponse(conn)
}

func (s *RepoConnectionService) ListRepoConnections(ctx context.Context, req *devopsv1.ListRepoConnectionsRequest) (*devopsv1.ListRepoConnectionsResponse, error) {
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/repoConnections",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
	})
	if err != nil {
		return nil, err
	}
	page, err := s.uc.ListRepoConnections(ctx, projName.Project, query)
	if err != nil {
		return nil, repoConnectionError(ctx, err)
	}
	items, err := s.plan.ToResponses(page.Items())
	if err != nil {
		return nil, err
	}
	return &devopsv1.ListRepoConnectionsResponse{
		RepoConnections: items,
		NextPageToken:   page.NextPageToken(),
	}, nil
}

func (s *RepoConnectionService) UpdateRepoConnection(ctx context.Context, req *devopsv1.UpdateRepoConnectionRequest) (*devopsv1.RepoConnection, error) {
	if req.GetRepoConnection() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "repo_connection is required")
	}
	connName, err := devopsv1.ParseRepoConnectionName(req.GetRepoConnection().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetRepoConnection(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateRepoConnection(ctx, connName, prepared)
	if err != nil {
		return nil, repoConnectionError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *RepoConnectionService) DeleteRepoConnection(ctx context.Context, req *devopsv1.DeleteRepoConnectionRequest) (*emptypb.Empty, error) {
	connName, err := devopsv1.ParseRepoConnectionName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteRepoConnection(ctx, connName, req.GetEtag(), req.GetAllowMissing()); err != nil {
		return nil, repoConnectionError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func repoConnectionError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorRepoConnectionErrorReasonClusterUnavailable("devops kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound):
			return devopsv1.ErrorRepoConnectionErrorReasonNotFound("repo connection not found")
		case errors.Is(err, biz.ErrAlreadyExists):
			return devopsv1.ErrorRepoConnectionErrorReasonAlreadyExists("%s", err.Error())
		case errors.Is(err, biz.ErrEtagMismatch):
			return devopsv1.ErrorRepoConnectionErrorReasonEtagMismatch("repo connection etag mismatch")
		case errors.Is(err, biz.ErrInUse):
			return devopsv1.ErrorRepoConnectionErrorReasonInUse("%s", err.Error())
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorRepoConnectionErrorReasonConflict("repo connection resource conflict")
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorRepoConnectionErrorReasonInvalidSpec("%s", err.Error())
		case errors.Is(err, biz.ErrClusterUnavailable):
			return unavailable
		}
		if se != nil && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden) {
			return se
		}
		if se != nil && se.Code == http.StatusBadRequest {
			return nil
		}
		return kerrors.InternalServer("INTERNAL", "internal server error")
	})
}
