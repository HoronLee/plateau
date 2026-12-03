package service

import (
	"context"
	"errors"
	"fmt"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// ProjectService adapts plateau.resourcemanager.v1.ProjectServiceServer to biz.ProjectUsecase.
type ProjectService struct {
	resourcemanagerv1.UnimplementedProjectServiceServer
	uc   *biz.ProjectUsecase
	plan *corecrud.ResourcePlan[*resourcemanagerv1.Project]
}

// NewProjectService constructs ProjectService.
func NewProjectService(uc *biz.ProjectUsecase) (*ProjectService, error) {
	if uc == nil {
		return nil, fmt.Errorf("resourcemanager project service: usecase is nil")
	}
	return &ProjectService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*resourcemanagerv1.Project](resourcemanagerv1.ProjectCRUDDescriptor()),
	}, nil
}

func (s *ProjectService) CreateProject(ctx context.Context, req *resourcemanagerv1.CreateProjectRequest) (*resourcemanagerv1.Project, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetProject() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "project is required")
	}
	orgName, err := resourcemanagerv1.ParseOrganizationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	projID, err := resolveResourceID(req.GetProjectId())
	if err != nil {
		return nil, err
	}
	projName := resourcemanagerv1.NewProjectName(projID)
	if err := projName.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetProject())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateProject(ctx, actor, orgName, projName, prepared)
	if err != nil {
		return nil, projectError(err)
	}
	return s.plan.ToResponse(created)
}

func (s *ProjectService) GetProject(ctx context.Context, req *resourcemanagerv1.GetProjectRequest) (*resourcemanagerv1.Project, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseProjectName(req.GetName())
	if err != nil {
		return nil, err
	}
	proj, err := s.uc.GetProject(ctx, actor, name)
	if err != nil {
		return nil, projectError(err)
	}
	return s.plan.ToResponse(proj)
}

func (s *ProjectService) ListProjects(ctx context.Context, req *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	orgName, err := resourcemanagerv1.ParseOrganizationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection:   orgName.MustFormat() + "/projects",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListProjects(ctx, actor, orgName, query, req.GetShowDeleted())
	if err != nil {
		return nil, projectError(err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &resourcemanagerv1.ListProjectsResponse{
		Projects:      items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *ProjectService) UpdateProject(ctx context.Context, req *resourcemanagerv1.UpdateProjectRequest) (*resourcemanagerv1.Project, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetProject() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "project is required")
	}
	name, err := resourcemanagerv1.ParseProjectName(req.GetProject().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetProject(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateProject(ctx, actor, name, prepared)
	if err != nil {
		return nil, projectError(err)
	}
	return s.plan.ToResponse(updated)
}

func (s *ProjectService) DeleteProject(ctx context.Context, req *resourcemanagerv1.DeleteProjectRequest) (*resourcemanagerv1.Project, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseProjectName(req.GetName())
	if err != nil {
		return nil, err
	}
	deleted, err := s.uc.DeleteProject(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, projectError(err)
	}
	return s.plan.ToResponse(deleted)
}

func (s *ProjectService) UndeleteProject(ctx context.Context, req *resourcemanagerv1.UndeleteProjectRequest) (*resourcemanagerv1.Project, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseProjectName(req.GetName())
	if err != nil {
		return nil, err
	}
	restored, err := s.uc.UndeleteProject(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, projectError(err)
	}
	return s.plan.ToResponse(restored)
}

func projectError(err error) error {
	if mapped := passThroughError(err); mapped != nil {
		return mapped
	}
	switch {
	case errors.Is(err, biz.ErrNotFound), errors.Is(err, biz.ErrProjectNotFound):
		return resourcemanagerv1.ErrorProjectErrorReasonNotFound("project not found")
	case errors.Is(err, biz.ErrOrganizationNotFound):
		return resourcemanagerv1.ErrorProjectErrorReasonOrganizationNotFound("parent organization not found")
	case errors.Is(err, biz.ErrAlreadyExists):
		return resourcemanagerv1.ErrorProjectErrorReasonAlreadyExists("project already exists")
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return resourcemanagerv1.ErrorProjectErrorReasonSlugAlreadyExists("project slug already exists in organization")
	case errors.Is(err, biz.ErrEtagMismatch):
		return resourcemanagerv1.ErrorProjectErrorReasonEtagMismatch("project etag mismatch")
	case errors.Is(err, biz.ErrInvalidState):
		return resourcemanagerv1.ErrorProjectErrorReasonInvalidState("invalid project state transition")
	case errors.Is(err, biz.ErrOrganizationFrozen):
		return resourcemanagerv1.ErrorProjectErrorReasonOrganizationFrozen("parent organization is frozen")
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return resourcemanagerv1.ErrorProjectErrorReasonDownstreamUnavailable("authorization service temporarily unavailable")
	default:
		return kerrors.InternalServer("INTERNAL", "internal server error").WithCause(err)
	}
}
