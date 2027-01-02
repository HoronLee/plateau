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
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/Servora-Kit/servora/transport/rules"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	fgaclient "github.com/openfga/go-sdk/client"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

type stubDeploymentRepo struct {
	items       []*devopsv1.Deployment
	lastLogQ    biz.DeploymentLogQuery
	lastInspect biz.DeploymentResourceKey
}

func (s *stubDeploymentRepo) ListDeployments(
	_ context.Context,
	parent devopsv1.ApplicationName,
	envFilter string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.Deployment], error) {
	var out []*devopsv1.Deployment
	for _, item := range s.items {
		if parent.Application != "-" && item.GetApplicationId() != parent.Application {
			continue
		}
		if envFilter != "" && item.GetEnv() != envFilter {
			continue
		}
		out = append(out, item)
	}
	return corecrud.NewListResult(query, out, "", nil)
}

func (s *stubDeploymentRepo) GetDeployment(
	_ context.Context,
	name devopsv1.DeploymentName,
) (*devopsv1.Deployment, error) {
	for _, item := range s.items {
		if item.GetApplicationId() == name.Application && item.GetEnv() == name.Deployment {
			return item, nil
		}
	}
	return nil, biz.ErrNotFound
}

func (s *stubDeploymentRepo) InspectDeploymentResource(
	_ context.Context,
	_ devopsv1.DeploymentName,
	target biz.DeploymentResourceKey,
) (*devopsv1.InspectDeploymentResourceResponse, error) {
	s.lastInspect = target
	return &devopsv1.InspectDeploymentResourceResponse{
		Group:            target.Group,
		Version:          "v1",
		Kind:             target.Kind,
		ResourceName:     target.ResourceName,
		LiveManifestYaml: "apiVersion: apps/v1\nkind: Deployment",
	}, nil
}

func (s *stubDeploymentRepo) WatchDeploymentLogs(
	_ context.Context,
	_ devopsv1.DeploymentName,
	query biz.DeploymentLogQuery,
	_ func() error,
	send func(*devopsv1.WatchDeploymentLogsResponse) error,
) error {
	s.lastLogQ = query
	if err := send(&devopsv1.WatchDeploymentLogsResponse{
		PodName:       query.PodName,
		ContainerName: query.ContainerName,
		Lines:         []string{"2026-12-31T10:00:00Z ready on :8080"},
	}); err != nil {
		return err
	}
	return send(&devopsv1.WatchDeploymentLogsResponse{
		PodName:       query.PodName,
		ContainerName: query.ContainerName,
		Eof:           true,
	})
}

func TestDeploymentHTTPRouteOrderWildcardListAndAuthz(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	const keyID = "test-devops-dep-kid"
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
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

	repo := &stubDeploymentRepo{
		items: []*devopsv1.Deployment{
			{
				Name:                   devopsv1.NewDeploymentName(projectID, "app-a", "prod").MustFormat(),
				ApplicationId:          "app-a",
				ApplicationDisplayName: "Alpha",
				Env:                    "prod",
				Location:               "local",
				SyncState:              devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNCED,
				HealthState:            devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_HEALTHY,
			},
			{
				Name:                   devopsv1.NewDeploymentName(projectID, "app-b", "staging").MustFormat(),
				ApplicationId:          "app-b",
				ApplicationDisplayName: "Beta",
				Env:                    "staging",
				Location:               "local",
				SyncState:              devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC,
				HealthState:            devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_PROGRESSING,
			},
		},
	}
	uc := biz.NewDeploymentUsecase(repo)
	svc := service.NewDeploymentService(uc)

	srv := khttp.NewServer(
		khttp.Timeout(5*time.Second),
		khttp.Middleware(
			authnjwt.ServerFor[authnjwt.TenantClaims](authn, rules.WithFuncs(devopsv1.AuthnRules)),
			openfga.Server(authorizer, rules.WithFuncs(devopsv1.AuthzRules)),
		),
	)
	devopsv1.RegisterDeploymentServiceHTTPServer(srv, svc)

	base := "http://localhost:20060/v1/devops/projects/" + projectID
	watchURL := base + "/applications/app-a/deployments/prod:watchLogs?podName=app-a-pod-1&containerName=web&previous=true&tailLines=200"
	inspectURL := base + "/applications/app-a/deployments/prod:inspectResource?group=apps&kind=Deployment&resourceName=app-a"
	getURL := base + "/applications/app-a/deployments/prod"
	wildcardListURL := base + "/applications/-/deployments?env=prod"

	// 1. Unauthenticated -> 401.
	req := httptest.NewRequest(http.MethodGet, getURL, nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// 2. Unauthorized outsider -> 403.
	req = httptest.NewRequest(http.MethodGet, wildcardListURL, nil)
	req.Header.Set("Authorization", "Bearer "+mintToken("outsider-1"))
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusForbidden, w.Code)

	viewerBearer := "Bearer " + mintToken("viewer-1")

	// 3. :watchLogs custom verb is NOT swallowed by GetDeployment {name}!
	req = httptest.NewRequest(http.MethodGet, watchURL, nil)
	req.Header.Set("Authorization", viewerBearer)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Header().Get("Content-Type"), "text/event-stream")
	require.Equal(t, "app-a-pod-1", repo.lastLogQ.PodName)
	require.Equal(t, "web", repo.lastLogQ.ContainerName)
	require.True(t, repo.lastLogQ.Previous)
	require.False(t, repo.lastLogQ.Follow)
	require.Equal(t, int32(200), repo.lastLogQ.TailLines)
	require.Contains(t, w.Body.String(), "ready on :8080")
	require.Contains(t, w.Body.String(), `"eof":true`)

	// 4. :inspectResource custom verb is NOT swallowed by GetDeployment {name}!
	req = httptest.NewRequest(http.MethodGet, inspectURL, nil)
	req.Header.Set("Authorization", viewerBearer)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, biz.DeploymentResourceKey{Group: "apps", Kind: "Deployment", ResourceName: "app-a"}, repo.lastInspect)
	inspectResp := new(devopsv1.InspectDeploymentResourceResponse)
	require.NoError(t, protojson.Unmarshal(w.Body.Bytes(), inspectResp))
	require.Contains(t, inspectResp.GetLiveManifestYaml(), "kind: Deployment")

	// 5. GetDeployment route works alongside custom verbs.
	req = httptest.NewRequest(http.MethodGet, getURL, nil)
	req.Header.Set("Authorization", viewerBearer)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	gotDep := new(devopsv1.Deployment)
	require.NoError(t, protojson.Unmarshal(w.Body.Bytes(), gotDep))
	require.Equal(t, "app-a", gotDep.GetApplicationId())
	require.Equal(t, "prod", gotDep.GetEnv())

	// 6. Wildcard ListDeployments (applications/-) resolves project AuthZ cleanly and filters by env.
	req = httptest.NewRequest(http.MethodGet, wildcardListURL, nil)
	req.Header.Set("Authorization", viewerBearer)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	listResp := new(devopsv1.ListDeploymentsResponse)
	require.NoError(t, protojson.Unmarshal(w.Body.Bytes(), listResp))
	require.Len(t, listResp.GetDeployments(), 1)
	require.Equal(t, "app-a", listResp.GetDeployments()[0].GetApplicationId())
}
