package service_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/app/devops/service/internal/service"
	"github.com/HoronLee/plateau/security"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	jwtkeypb "github.com/Servora-Kit/servora/api/go/servora/security/jwt/v1"
	"github.com/Servora-Kit/servora/transport/rules"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	fgaclient "github.com/openfga/go-sdk/client"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubPipelineRunRepo struct {
	items   []*devopsv1.PipelineRun
	watchFn func(
		ctx context.Context,
		name devopsv1.PipelineRunName,
		query biz.PipelineRunLogQuery,
		onWait func() error,
		send func(*devopsv1.WatchPipelineRunLogsResponse) error,
	) error
}

func (s *stubPipelineRunRepo) ListPipelineRuns(context.Context, string) (*biz.PipelineRunListOutput, error) {
	return &biz.PipelineRunListOutput{Items: s.items}, nil
}

func (s *stubPipelineRunRepo) GetPipelineRun(_ context.Context, name devopsv1.PipelineRunName) (*devopsv1.PipelineRun, error) {
	for _, item := range s.items {
		if item.GetUid() == name.PipelineRun || item.GetK8SName() == name.PipelineRun {
			return item, nil
		}
	}
	return s.items[0], nil
}

func (s *stubPipelineRunRepo) WatchPipelineRunLogs(
	ctx context.Context,
	name devopsv1.PipelineRunName,
	query biz.PipelineRunLogQuery,
	onWait func() error,
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
) error {
	if s.watchFn != nil {
		return s.watchFn(ctx, name, query, onWait, send)
	}
	if err := send(&devopsv1.WatchPipelineRunLogsResponse{
		TaskName:      query.TaskName,
		StepName:      query.StepName,
		Lines:         []string{"hello from sse"},
		StorageSource: devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE,
	}); err != nil {
		return err
	}
	return send(&devopsv1.WatchPipelineRunLogsResponse{
		TaskName:      query.TaskName,
		StepName:      query.StepName,
		StorageSource: devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE,
		Eof:           true,
	})
}

func TestPipelineRunServiceListFiltersAndOrders(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	base := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	repo := &stubPipelineRunRepo{items: []*devopsv1.PipelineRun{
		{Uid: "a", ApplicationId: "api", TargetBranch: "main", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, CreateTime: timestamppb.New(base)},
		{Uid: "b", ApplicationId: "api", TargetBranch: "Main", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_FAILED, CreateTime: timestamppb.New(base.Add(time.Minute))},
		{Uid: "c", ApplicationId: "worker", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, CreateTime: timestamppb.New(base.Add(2 * time.Minute))},
	}}
	uc, err := biz.NewPipelineRunUsecase(repo)
	require.NoError(t, err)
	svc, err := service.NewPipelineRunService(uc)
	require.NoError(t, err)

	parent := "projects/" + projectID

	// Default order is create_time desc.
	all, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{Parent: parent})
	require.NoError(t, err)
	require.Len(t, all.GetPipelineRuns(), 3)
	require.Equal(t, "c", all.GetPipelineRuns()[0].GetUid())

	// First-class enum filter.
	succeeded, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent: parent,
		State:  devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
	})
	require.NoError(t, err)
	require.Len(t, succeeded.GetPipelineRuns(), 2)

	// Git refs differing only by case identify distinct branches.
	branch, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:       parent,
		TargetBranch: "Main",
	})
	require.NoError(t, err)
	require.Len(t, branch.GetPipelineRuns(), 1)
	require.Equal(t, "b", branch.GetPipelineRuns()[0].GetUid())
	fullRef, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:       parent,
		TargetBranch: "refs/heads/main",
	})
	require.NoError(t, err)
	require.Len(t, fullRef.GetPipelineRuns(), 1)
	require.Equal(t, "a", fullRef.GetPipelineRuns()[0].GetUid())

	// AIP-160 filter on enum combined with application filter.
	filtered, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:        parent,
		ApplicationId: "api",
		Filter:        `state = PIPELINE_RUN_STATE_FAILED`,
	})
	require.NoError(t, err)
	require.Len(t, filtered.GetPipelineRuns(), 1)
	require.Equal(t, "b", filtered.GetPipelineRuns()[0].GetUid())

	// Pagination keeps deterministic cursor.
	page1, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{Parent: parent, PageSize: 2})
	require.NoError(t, err)
	require.Len(t, page1.GetPipelineRuns(), 2)
	require.NotEmpty(t, page1.GetNextPageToken())
	page2, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:    parent,
		PageSize:  2,
		PageToken: page1.GetNextPageToken(),
	})
	require.NoError(t, err)
	require.Len(t, page2.GetPipelineRuns(), 1)
	require.Equal(t, "a", page2.GetPipelineRuns()[0].GetUid())
}

func TestPipelineRunHTTPWatchLogsRouteOrderAndAuthz(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	const keyID = "test-devops-sse-kid"
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"kid": keyID,
				"n":   base64.RawURLEncoding.EncodeToString(rsaKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.E)).Bytes()),
			}},
		})
	}))
	t.Cleanup(jwksSrv.Close)

	authn, cleanup, err := authnjwt.NewDefault(&jwtconfpb.JwtAuthnConfig{
		Issuer:   jwksSrv.URL,
		Audience: "console",
		Jwks:     &jwtkeypb.JWKS{Uri: jwksSrv.URL + "/keys"},
	})
	require.NoError(t, err)
	t.Cleanup(cleanup)

	mintToken := func(userID string) string {
		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, authnjwt.AccessClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    jwksSrv.URL,
				Subject:   userID,
				Audience:  jwt.ClaimStrings{"console"},
				IssuedAt:  jwt.NewNumericDate(now),
				ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
				ID:        uuid.NewString(),
			},
			ClientID:  "console",
			TokenUse:  "access",
			ActorType: security.ActorTypeHuman,
		})
		tok.Header["kid"] = keyID
		tok.Header["typ"] = "JWT"
		signed, signErr := tok.SignedString(rsaKey)
		require.NoError(t, signErr)
		return signed
	}

	fgaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/batch-check") {
			var payload struct {
				Checks []struct {
					CorrelationID string `json:"correlation_id"`
					TupleKey      struct {
						User     string `json:"user"`
						Relation string `json:"relation"`
						Object   string `json:"object"`
					} `json:"tuple_key"`
				} `json:"checks"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			res := make(map[string]any, len(payload.Checks))
			for _, c := range payload.Checks {
				allowed := c.TupleKey.User == "user:viewer-1" &&
					c.TupleKey.Relation == "can_view_devops" &&
					c.TupleKey.Object == "project:"+projectID
				res[c.CorrelationID] = map[string]any{"allowed": allowed}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": res})
			return
		}
		var payload struct {
			TupleKey struct {
				User     string `json:"user"`
				Relation string `json:"relation"`
				Object   string `json:"object"`
			} `json:"tuple_key"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		allowed := payload.TupleKey.User == "user:viewer-1" &&
			payload.TupleKey.Relation == "can_view_devops" &&
			payload.TupleKey.Object == "project:"+projectID
		_ = json.NewEncoder(w).Encode(map[string]any{"allowed": allowed})
	}))
	t.Cleanup(fgaSrv.Close)

	fgaSDK, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               fgaSrv.URL,
		StoreId:              "01H00000000000000000000000",
		AuthorizationModelId: "01H00000000000000000000001",
	})
	require.NoError(t, err)
	authorizer, err := openfga.NewDefault(fgaSDK)
	require.NoError(t, err)

	var seenQuery biz.PipelineRunLogQuery
	repo := &stubPipelineRunRepo{
		items: []*devopsv1.PipelineRun{{
			Name:    "projects/" + projectID + "/pipelineRuns/uid-1",
			Uid:     "uid-1",
			K8SName: "api-ci-abc12",
		}},
		watchFn: func(_ context.Context, _ devopsv1.PipelineRunName, q biz.PipelineRunLogQuery, _ func() error, send func(*devopsv1.WatchPipelineRunLogsResponse) error) error {
			seenQuery = q
			if err := send(&devopsv1.WatchPipelineRunLogsResponse{
				TaskName:      q.TaskName,
				StepName:      q.StepName,
				Lines:         []string{"stream ok"},
				StorageSource: devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE,
			}); err != nil {
				return err
			}
			return send(&devopsv1.WatchPipelineRunLogsResponse{
				TaskName:      q.TaskName,
				StepName:      q.StepName,
				StorageSource: devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE,
				Eof:           true,
			})
		},
	}
	uc, err := biz.NewPipelineRunUsecase(repo)
	require.NoError(t, err)
	svc, err := service.NewPipelineRunService(uc)
	require.NoError(t, err)

	srv := khttp.NewServer(
		khttp.Timeout(5*time.Second),
		khttp.Middleware(
			authnjwt.ServerFor[authnjwt.TenantClaims](authn, rules.WithFuncs(devopsv1.AuthnRules)),
			openfga.Server(authorizer, rules.WithFuncs(devopsv1.AuthzRules)),
		),
	)
	devopsv1.RegisterPipelineRunServiceHTTPServer(srv, svc)

	watchURL := "http://localhost:20060/v1/devops/projects/" + projectID + "/pipelineRuns/api-ci-abc12:watchLogs?taskName=build&stepName=step-compile&follow=false&tailLines=50"
	getURL := "http://localhost:20060/v1/devops/projects/" + projectID + "/pipelineRuns/api-ci-abc12"

	// 1. Missing token -> 401 Unauthorized.
	req := httptest.NewRequest(http.MethodGet, watchURL, nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// 2. Unauthorized user -> 403 Forbidden.
	req = httptest.NewRequest(http.MethodGet, watchURL, nil)
	req.Header.Set("Authorization", "Bearer "+mintToken("outsider-1"))
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusForbidden, w.Code)

	// 3. Authorized viewer hits :watchLogs (not swallowed by GetPipelineRun), binds camelCase query params, and strips "step-" prefix.
	req = httptest.NewRequest(http.MethodGet, watchURL, nil)
	req.Header.Set("Authorization", "Bearer "+mintToken("viewer-1"))
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Header().Get("Content-Type"), "text/event-stream")
	require.Equal(t, "build", seenQuery.TaskName)
	require.Equal(t, "compile", seenQuery.StepName)
	require.NotNil(t, seenQuery.Follow)
	require.False(t, *seenQuery.Follow)
	require.Equal(t, int32(50), seenQuery.TailLines)
	require.Contains(t, w.Body.String(), "stream ok")
	require.Contains(t, w.Body.String(), `"eof":true`)

	// 4. GetPipelineRun route still works cleanly alongside :watchLogs.
	req = httptest.NewRequest(http.MethodGet, getURL, nil)
	req.Header.Set("Authorization", "Bearer "+mintToken("viewer-1"))
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got := new(devopsv1.PipelineRun)
	require.NoError(t, protojson.Unmarshal(w.Body.Bytes(), got))
	require.Equal(t, "uid-1", got.GetUid())
}
