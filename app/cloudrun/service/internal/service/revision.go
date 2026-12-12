package service

import (
	"context"
	"errors"
	"fmt"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/go-kratos/kratos/v3/transport"
	"go.einride.tech/aip/resourcename"
	"google.golang.org/grpc/metadata"
)

const (
	actionViewCloudRun  = "can_view_cloudrun"
	resourceTypeProject = "project"
)

// RevisionService adapts plateau.cloudrun.v1.RevisionServiceServer to biz.RevisionUsecase
// and enforces stream-level ServiceClaims + OpenFGA authorization on gRPC server streams.
type RevisionService struct {
	cloudrunv1.UnimplementedRevisionServiceServer
	uc         *biz.RevisionUsecase
	plan       *corecrud.ResourcePlan[*cloudrunv1.Revision]
	jwtAuthn   *jwt.Authenticator
	authorizer *openfga.Authorizer
}

// NewRevisionService constructs RevisionService.
func NewRevisionService(
	uc *biz.RevisionUsecase,
	jwtAuthn *jwt.Authenticator,
	authorizer *openfga.Authorizer,
) (*RevisionService, error) {
	if uc == nil {
		return nil, fmt.Errorf("cloudrun revision service: usecase is nil")
	}
	if jwtAuthn == nil {
		return nil, fmt.Errorf("cloudrun revision service: jwt authenticator is nil")
	}
	if authorizer == nil {
		return nil, fmt.Errorf("cloudrun revision service: openfga authorizer is nil")
	}
	return &RevisionService{
		uc:         uc,
		plan:       corecrud.MustBuildResourcePlan[*cloudrunv1.Revision](cloudrunv1.RevisionCRUDDescriptor()),
		jwtAuthn:   jwtAuthn,
		authorizer: authorizer,
	}, nil
}

func (s *RevisionService) GetRevision(ctx context.Context, req *cloudrunv1.GetRevisionRequest) (*cloudrunv1.Revision, error) {
	revName, err := parseConcreteRevisionName("name", req.GetName())
	if err != nil {
		return nil, err
	}
	rev, err := s.uc.GetRevision(ctx, revName)
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	return s.plan.ToResponse(rev)
}

func (s *RevisionService) ListRevisions(ctx context.Context, req *cloudrunv1.ListRevisionsRequest) (*cloudrunv1.ListRevisionsResponse, error) {
	svcName, err := parseConcreteServiceName("parent", req.GetParent())
	if err != nil {
		return nil, err
	}
	revisions, nextToken, err := s.uc.ListRevisions(ctx, svcName, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	items, err := s.plan.ToResponses(revisions)
	if err != nil {
		return nil, err
	}
	return &cloudrunv1.ListRevisionsResponse{
		Revisions:     items,
		NextPageToken: nextToken,
	}, nil
}

func (s *RevisionService) WatchRevisionLogs(
	req *cloudrunv1.WatchRevisionLogsRequest,
	stream cloudrunv1.RevisionService_WatchRevisionLogsServer,
) error {
	ctx, cancel := svrhttp.StreamContext(stream.Context())
	defer cancel()
	if actor, ok := security.ActorFrom(ctx); !ok || actor.Type == security.ActorTypeAnonymous || !actor.Valid() {
		authedCtx, err := s.authorizeGRPCStream(ctx, req.GetName())
		if err != nil {
			return err
		}
		ctx = authedCtx
	}

	revName, err := parseConcreteRevisionName("name", req.GetName())
	if err != nil {
		return err
	}

	err = s.uc.WatchRevisionLogs(
		ctx,
		revName,
		req.GetPodName(),
		req.TailLines,
		req.SinceSeconds,
		req.Follow,
		req.Previous,
		stream.Send,
	)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil
		}
		return serviceError(ctx, err)
	}
	return nil
}

// authorizeGRPCStream guards gRPC server-streaming WatchRevisionLogs (:20051), where Kratos
// unary middleware does not run automatically, enforcing identical ServiceClaims + OpenFGA checks.
func (s *RevisionService) authorizeGRPCStream(ctx context.Context, rawRevisionName string) (context.Context, error) {
	authHeader := incomingAuthorizationHeader(ctx)
	actor, err := jwt.AuthenticateFor[jwt.ServiceClaims](ctx, s.jwtAuthn, authHeader)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication failed").WithCause(err)
	}

	revName, err := cloudrunv1.ParseRevisionName(rawRevisionName)
	if err != nil || revName.Project == resourcename.Wildcard {
		return nil, securityerrorspb.ErrorSecurityErrorReasonInvalidArgument("invalid authorization argument")
	}

	allowed, err := s.authorizer.Check(ctx, actor, actionViewCloudRun, resourceTypeProject, revName.Project)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
	}
	if !allowed {
		return nil, securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied")
	}
	return security.WithActor(ctx, actor), nil
}

func incomingAuthorizationHeader(ctx context.Context) string {
	if tr, ok := transport.FromServerContext(ctx); ok && tr != nil && tr.RequestHeader() != nil {
		if val := tr.RequestHeader().Get("Authorization"); val != "" {
			return val
		}
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if vals := md.Get("authorization"); len(vals) > 0 {
			return vals[0]
		}
	}
	return ""
}

func parseConcreteRevisionName(field, raw string) (cloudrunv1.RevisionName, error) {
	name, err := cloudrunv1.ParseRevisionName(raw)
	if err != nil {
		return cloudrunv1.RevisionName{}, err
	}
	if name.ContainsWildcard() {
		return cloudrunv1.RevisionName{}, corecrud.InvalidResourceName(field, "revision resource name must not contain wildcard '-'")
	}
	return name, nil
}
