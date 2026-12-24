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

// RepoConnService adapts plateau.devops.v1.RepoConnServiceServer to biz.RepoConnUsecase.
type RepoConnService struct {
	devopsv1.UnimplementedRepoConnServiceServer
	uc   *biz.RepoConnUsecase
	plan *corecrud.ResourcePlan[*devopsv1.RepoConn]
}

// NewRepoConnService constructs RepoConnService with a precompiled CRUD ResourcePlan.
func NewRepoConnService(uc *biz.RepoConnUsecase) (*RepoConnService, error) {
	if uc == nil {
		return nil, fmt.Errorf("devops repo connection service: usecase is nil")
	}
	return &RepoConnService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor()),
	}, nil
}

func (s *RepoConnService) CreateRepoConn(ctx context.Context, req *devopsv1.CreateRepoConnRequest) (*devopsv1.RepoConn, error) {
	if req.GetRepoConn() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "repo_conn is required")
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	rawID := req.GetRepoConnId()
	if rawID != "" {
		if err := biz.ValidateResourceID(rawID, "repo_conn"); err != nil {
			return nil, repoConnError(ctx, err)
		}
	}
	connName := devopsv1.NewRepoConnName(projName.Project, rawID)
	prepared, err := s.plan.PrepareCreate(req.GetRepoConn())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateRepoConn(ctx, connName, prepared, req.GetAutoSetupWebhook())
	if err != nil {
		return nil, repoConnError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *RepoConnService) GetRepoConn(ctx context.Context, req *devopsv1.GetRepoConnRequest) (*devopsv1.RepoConn, error) {
	connName, err := devopsv1.ParseRepoConnName(req.GetName())
	if err != nil {
		return nil, err
	}
	conn, err := s.uc.GetRepoConn(ctx, connName)
	if err != nil {
		return nil, repoConnError(ctx, err)
	}
	return s.plan.ToResponse(conn)
}

func (s *RepoConnService) ListRepoConns(ctx context.Context, req *devopsv1.ListRepoConnsRequest) (*devopsv1.ListRepoConnsResponse, error) {
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/repoConns",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
	})
	if err != nil {
		return nil, err
	}
	page, err := s.uc.ListRepoConns(ctx, projName.Project, query)
	if err != nil {
		return nil, repoConnError(ctx, err)
	}
	items, err := s.plan.ToResponses(page.Items())
	if err != nil {
		return nil, err
	}
	return &devopsv1.ListRepoConnsResponse{
		RepoConns:     items,
		NextPageToken: page.NextPageToken(),
	}, nil
}

func (s *RepoConnService) UpdateRepoConn(ctx context.Context, req *devopsv1.UpdateRepoConnRequest) (*devopsv1.RepoConn, error) {
	if req.GetRepoConn() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "repo_conn is required")
	}
	connName, err := devopsv1.ParseRepoConnName(req.GetRepoConn().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetRepoConn(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateRepoConn(ctx, connName, prepared, req.GetAutoSetupWebhook())
	if err != nil {
		return nil, repoConnError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *RepoConnService) DeleteRepoConn(ctx context.Context, req *devopsv1.DeleteRepoConnRequest) (*emptypb.Empty, error) {
	connName, err := devopsv1.ParseRepoConnName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteRepoConn(ctx, connName, req.GetEtag(), req.GetAllowMissing()); err != nil {
		return nil, repoConnError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *RepoConnService) DiscoverRepos(ctx context.Context, req *devopsv1.DiscoverReposRequest) (*devopsv1.DiscoverReposResponse, error) {
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	repos, err := s.uc.DiscoverRepos(
		ctx,
		projName.Project,
		req.GetProvider(),
		req.GetProviderUrl(),
		req.GetToken(),
		req.GetRepoConnId(),
		req.GetQuery(),
	)
	if err != nil {
		return nil, repoConnError(ctx, err)
	}
	return &devopsv1.DiscoverReposResponse{Repos: repos}, nil
}

func (s *RepoConnService) SetupRepoWebhook(ctx context.Context, req *devopsv1.SetupRepoWebhookRequest) (*devopsv1.RepoConn, error) {
	connName, err := devopsv1.ParseRepoConnName(req.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.SetupRepoWebhook(ctx, connName)
	if err != nil {
		return nil, repoConnError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func repoConnError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorRepoConnErrorReasonClusterUnavailable("devops kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound):
			return devopsv1.ErrorRepoConnErrorReasonNotFound("repo connection not found")
		case errors.Is(err, biz.ErrAlreadyExists):
			return devopsv1.ErrorRepoConnErrorReasonAlreadyExists("%s", err.Error())
		case errors.Is(err, biz.ErrEtagMismatch):
			return devopsv1.ErrorRepoConnErrorReasonEtagMismatch("repo connection etag mismatch")
		case errors.Is(err, biz.ErrInUse):
			return devopsv1.ErrorRepoConnErrorReasonInUse("%s", err.Error())
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorRepoConnErrorReasonConflict("repo connection resource conflict")
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorRepoConnErrorReasonInvalidSpec("%s", err.Error())
		case errors.Is(err, biz.ErrGitAuthFailed):
			return devopsv1.ErrorRepoConnErrorReasonGitAuthFailed("%s", biz.GitUpstreamDetail(err))
		case errors.Is(err, biz.ErrGitUpstreamUnavailable):
			return devopsv1.ErrorRepoConnErrorReasonGitUpstreamUnavailable("%s", biz.GitUpstreamDetail(err))
		case errors.Is(err, biz.ErrWebhookUnsupported), errors.Is(err, biz.ErrGitProviderUnsupported):
			return devopsv1.ErrorRepoConnErrorReasonWebhookUnsupported("%s", err.Error())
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
