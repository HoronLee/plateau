package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

const (
	defaultArtifactRepoPageSize = 50
	maxArtifactRepoPageSize     = 200
)

// ArtifactService adapts plateau.devops.v1.ArtifactServiceServer to biz.ArtifactUsecase.
type ArtifactService struct {
	devopsv1.UnimplementedArtifactServiceServer
	uc         *biz.ArtifactUsecase
	plan       *corecrud.ResourcePlan[*devopsv1.Artifact]
	listFields *slicecrud.ListFields[*devopsv1.Artifact]
}

// NewArtifactService constructs ArtifactService with precompiled AIP CRUD filtering, ordering, and pagination.
func NewArtifactService(uc *biz.ArtifactUsecase) (*ArtifactService, error) {
	if uc == nil {
		return nil, fmt.Errorf("devops artifact service: usecase is nil")
	}
	listFields, err := slicecrud.NewListFields[*devopsv1.Artifact](
		slicecrud.Bind(devopsv1.ArtifactFields.Digest, func(a *devopsv1.Artifact) string {
			return a.GetDigest()
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.ArtifactFields.Platform, func(a *devopsv1.Artifact) string {
			return a.GetPlatform()
		}).Filter(),
		slicecrud.Bind(devopsv1.ArtifactFields.SizeBytes, func(a *devopsv1.Artifact) int64 {
			return a.GetSizeBytes()
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.ArtifactFields.InRegistry, func(a *devopsv1.Artifact) bool {
			return a.GetInRegistry()
		}).Filter(),
		slicecrud.Bind(devopsv1.ArtifactFields.PushTime, func(a *devopsv1.Artifact) time.Time {
			if a.GetPushTime() == nil {
				return time.Time{}
			}
			return a.GetPushTime().AsTime()
		}).Filter().Order(),
		slicecrud.DefaultOrder[*devopsv1.Artifact](devopsv1.ArtifactFields.PushTime, corecrud.OrderDescending),
		slicecrud.CursorKey("digest", corecrud.OrderAscending, func(a *devopsv1.Artifact) string {
			return a.GetDigest()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops artifact service: build list fields: %w", err)
	}
	return &ArtifactService{
		uc:         uc,
		plan:       corecrud.MustBuildResourcePlan[*devopsv1.Artifact](devopsv1.ArtifactCRUDDescriptor()),
		listFields: listFields,
	}, nil
}

func (s *ArtifactService) ListArtifactRepos(
	ctx context.Context,
	req *devopsv1.ListArtifactReposRequest,
) (*devopsv1.ListArtifactReposResponse, error) {
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	pageSize := int(req.GetPageSize())
	if pageSize <= 0 {
		pageSize = defaultArtifactRepoPageSize
	} else if pageSize > maxArtifactRepoPageSize {
		pageSize = maxArtifactRepoPageSize
	}
	scope := "devops.artifactRepos.v1|" + projName.Project + "|" + strings.ToLower(strings.TrimSpace(req.GetQuery()))
	offset, err := decodeArtifactRepoCursor(req.GetPageToken(), scope)
	if err != nil {
		return nil, err
	}

	out, err := s.uc.ListArtifactRepos(ctx, projName.Project, req.GetQuery())
	if err != nil {
		return nil, artifactError(ctx, err)
	}

	total := len(out.Items)
	if offset > total {
		offset = total
	}
	end := min(offset+pageSize, total)
	pageItems := out.Items[offset:end]
	var nextToken string
	if end < total {
		nextToken, err = encodeArtifactRepoCursor(scope, end)
		if err != nil {
			return nil, artifactError(ctx, err)
		}
	}

	return &devopsv1.ListArtifactReposResponse{
		Repos:            pageItems,
		NextPageToken:    nextToken,
		RegistryDegraded: out.RegistryDegraded,
		RegistryUrl:      out.RegistryURL,
	}, nil
}

func (s *ArtifactService) ListArtifacts(
	ctx context.Context,
	req *devopsv1.ListArtifactsRequest,
) (*devopsv1.ListArtifactsResponse, error) {
	appName, err := devopsv1.ParseApplicationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if appName.ContainsWildcard() {
		return nil, devopsv1.ErrorArtifactErrorReasonInvalidArgument("application parent must not contain wildcards")
	}

	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/artifacts",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
		OrderBy:    req.GetOrderBy(),
	})
	if err != nil {
		return nil, err
	}

	out, err := s.uc.ListArtifacts(ctx, appName, req.GetQuery())
	if err != nil {
		return nil, artifactError(ctx, err)
	}

	fingerprint := strings.Join([]string{
		"devops.artifacts.v1",
		appName.Project,
		appName.Application,
		strings.ToLower(strings.TrimSpace(req.GetQuery())),
	}, "|")
	page, err := slicecrud.List(out.Items, query, s.listFields, []byte(fingerprint))
	if err != nil {
		return nil, artifactError(ctx, err)
	}

	return &devopsv1.ListArtifactsResponse{
		Artifacts:        page.Items(),
		NextPageToken:    page.NextPageToken(),
		Repo:             out.Repo,
		RegistryWebUrl:   out.RegistryWebURL,
		RegistryExternal: out.RegistryExternal,
		RegistryDegraded: out.RegistryDegraded,
	}, nil
}

type artifactRepoCursor struct {
	Scope  string `json:"s"`
	Offset int    `json:"o"`
}

func encodeArtifactRepoCursor(scope string, offset int) (string, error) {
	raw, err := json.Marshal(artifactRepoCursor{Scope: scope, Offset: offset})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeArtifactRepoCursor(token, scope string) (int, error) {
	if strings.TrimSpace(token) == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return 0, corecrud.InvalidPageToken("page_token", "invalid page_token")
	}
	var cur artifactRepoCursor
	if err := json.Unmarshal(raw, &cur); err != nil || cur.Scope != scope || cur.Offset < 0 {
		return 0, corecrud.InvalidPageToken("page_token", "page_token does not match request scope")
	}
	return cur.Offset, nil
}

func artifactError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorArtifactErrorReasonClusterUnavailable("devops kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrApplicationNotFound):
			return devopsv1.ErrorArtifactErrorReasonApplicationNotFound("%s", err.Error())
		case errors.Is(err, biz.ErrNotFound):
			return devopsv1.ErrorArtifactErrorReasonNotFound("artifact not found")
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorArtifactErrorReasonInvalidArgument("%s", err.Error())
		case errors.Is(err, biz.ErrRegistryUnavailable):
			return devopsv1.ErrorArtifactErrorReasonRegistryUnavailable("%s", err.Error())
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorArtifactErrorReasonConflict("devops resource ownership conflict")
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
