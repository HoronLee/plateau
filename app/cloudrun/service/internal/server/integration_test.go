package server_test

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data"
	entmodel "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/server"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/service"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	jwtkeypb "github.com/Servora-Kit/servora/api/go/servora/security/jwt/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"knative.dev/pkg/apis"
	duckv1 "knative.dev/pkg/apis/duck/v1"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

const (
	testIssuer   = "https://id.plateau.test"
	testAudience = "https://api.plateau.test"
	testStoreID  = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	testModelID  = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
)

type fgaTuple struct {
	User     string `json:"user"`
	Relation string `json:"relation"`
	Object   string `json:"object"`
}

type fakeCloudRunFGAServer struct {
	mu     sync.RWMutex
	tuples map[fgaTuple]struct{}
	srv    *httptest.Server
	client *fgaclient.OpenFgaClient
}

func newFakeCloudRunFGAServer(t *testing.T, seed ...fgaTuple) *fakeCloudRunFGAServer {
	t.Helper()
	f := &fakeCloudRunFGAServer{
		tuples: make(map[fgaTuple]struct{}, len(seed)),
	}
	for _, tp := range seed {
		f.tuples[tp] = struct{}{}
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/check") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			TupleKey fgaTuple `json:"tuple_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.RLock()
		allowed := f.evalProject(body.TupleKey.User, body.TupleKey.Relation, body.TupleKey.Object)
		f.mu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"allowed": allowed})
	}))
	t.Cleanup(f.srv.Close)

	cli, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               f.srv.URL,
		StoreId:              testStoreID,
		AuthorizationModelId: testModelID,
		RetryParams:          &fgasdk.RetryParams{MaxRetry: 1, MinWaitInMs: 1},
	})
	require.NoError(t, err)
	f.client = cli
	return f
}

func (f *fakeCloudRunFGAServer) hasDirect(user, rel, obj string) bool {
	_, ok := f.tuples[fgaTuple{User: user, Relation: rel, Object: obj}]
	return ok
}

func (f *fakeCloudRunFGAServer) evalProject(user, rel, obj string) bool {
	switch rel {
	case "can_view_cloudrun":
		return f.hasDirect(user, "can_view_cloudrun", obj) || f.hasDirect(user, "viewer", obj) || f.hasDirect(user, "editor", obj) || f.hasDirect(user, "admin", obj)
	case "can_manage_cloudrun":
		return f.hasDirect(user, "can_manage_cloudrun", obj) || f.hasDirect(user, "editor", obj) || f.hasDirect(user, "admin", obj)
	default:
		return false
	}
}

type minimalK8sBackend struct {
	mu       sync.Mutex
	srv      *httptest.Server
	services map[string]*servingv1.Service
}

func newMinimalK8sBackend(t *testing.T) *minimalK8sBackend {
	t.Helper()
	b := &minimalK8sBackend{
		services: make(map[string]*servingv1.Service),
	}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		b.mu.Lock()
		defer b.mu.Unlock()

		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v1/namespaces/") && !strings.Contains(strings.TrimPrefix(p, "/api/v1/namespaces/"), "/"):
			nsName := strings.TrimPrefix(p, "/api/v1/namespaces/")
			_ = json.NewEncoder(w).Encode(&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: nsName,
					UID:  "local-uid",
					Labels: map[string]string{
						k8s.LabelWorkloadNamespace: "true",
						k8s.LabelManagedBy:         k8s.ManagedByPlateau,
						k8s.MetadataKeyProduct:     ns.CloudRun.Product,
						k8s.MetadataKeyProjectID:   "proj-alpha",
					},
					Annotations: map[string]string{
						k8s.MetadataKeyProjectID: "proj-alpha",
						k8s.LabelLocation:        "local",
					},
				},
			})

		case strings.HasSuffix(p, "/pods"):
			_ = json.NewEncoder(w).Encode(&corev1.PodList{})

		case strings.Contains(p, "/secrets"):
			if r.Method != http.MethodPost && r.Method != http.MethodPut {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(&metav1.Status{Status: metav1.StatusFailure, Code: 404, Reason: metav1.StatusReasonNotFound})
				return
			}
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var secret corev1.Secret
			if _, _, err := scheme.Codecs.UniversalDeserializer().Decode(raw, nil, &secret); err != nil || secret.Name == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Method == http.MethodPost {
				secret.UID = types.UID(uuid.NewString())
				secret.ResourceVersion = "1"
				w.WriteHeader(http.StatusCreated)
			} else {
				if !strings.HasSuffix(p, "/"+secret.Name) || len(secret.OwnerReferences) != 1 {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				owner := secret.OwnerReferences[0]
				if svc, ok := b.services[owner.Name]; !ok || owner.UID != svc.UID {
					w.WriteHeader(http.StatusConflict)
					return
				}
				secret.ResourceVersion = "2"
			}
			_ = json.NewEncoder(w).Encode(&secret)

		case strings.Contains(p, "/apis/serving.knative.dev/v1/namespaces/") && strings.Contains(p, "/services"):
			if r.Method == http.MethodPost {
				var svc servingv1.Service
				_ = json.NewDecoder(r.Body).Decode(&svc)
				svc.UID = types.UID(uuid.NewString())
				svc.Generation = 1
				svc.ResourceVersion = "1"
				u, _ := apis.ParseURL("https://demo.run.plateau.localhost")
				svc.Status = servingv1.ServiceStatus{
					Status: duckv1.Status{ObservedGeneration: 1},
					ConfigurationStatusFields: servingv1.ConfigurationStatusFields{
						LatestCreatedRevisionName: svc.Name + "-00001",
						LatestReadyRevisionName:   svc.Name + "-00001",
					},
					RouteStatusFields: servingv1.RouteStatusFields{URL: u},
				}
				b.services[svc.Name] = &svc
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(&svc)
				return
			}
			svcName := p[strings.LastIndex(p, "/")+1:]
			if svc, ok := b.services[svcName]; ok {
				_ = json.NewEncoder(w).Encode(svc)
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(&metav1.Status{Status: metav1.StatusFailure, Code: 404, Reason: metav1.StatusReasonNotFound})

		case strings.HasSuffix(p, "/revisions"):
			items := make([]servingv1.Revision, 0, len(b.services))
			for svcID, svc := range b.services {
				revID := svcID + "-00001"
				items = append(items, servingv1.Revision{
					ObjectMeta: metav1.ObjectMeta{
						Name:      revID,
						Namespace: svc.Namespace,
						UID:       types.UID("uid-" + revID),
						Labels:    map[string]string{serving.ServiceLabelKey: svcID, serving.ServiceUIDLabelKey: string(svc.UID)},
					},
				})
			}
			_ = json.NewEncoder(w).Encode(&servingv1.RevisionList{Items: items})

		case strings.Contains(p, "/revisions/"):
			revID := p[strings.LastIndex(p, "/")+1:]
			svcID := strings.TrimSuffix(revID, "-00001")
			svc, ok := b.services[svcID]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(&metav1.Status{Status: metav1.StatusFailure, Code: 404, Reason: metav1.StatusReasonNotFound})
				return
			}
			_ = json.NewEncoder(w).Encode(&servingv1.Revision{
				ObjectMeta: metav1.ObjectMeta{
					Name:      revID,
					Namespace: svc.Namespace,
					UID:       types.UID("uid-" + revID),
					Labels:    map[string]string{serving.ServiceLabelKey: svcID, serving.ServiceUIDLabelKey: string(svc.UID)},
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(b.srv.Close)
	return b
}

type cloudRunHarness struct {
	catalog  *entmodel.Client
	httpBase string
	httpSrv  *khttp.Server
	revGRPC  cloudrunv1.RevisionServiceClient
	svcGRPC  cloudrunv1.ServiceServiceClient
	signer   *securityjwt.Signer
}

type transportRevisionRepo struct {
	biz.RevisionRepo
	active atomic.Int32
}

func (r *transportRevisionRepo) ListRevisionLogs(_ context.Context, _ cloudrunv1.RevisionName, _ string, query biz.LogListQuery) (biz.LogPage, error) {
	page := biz.LogPage{RetentionStartTime: time.Now().UTC().Add(-7 * 24 * time.Hour)}
	if !strings.Contains("server listening on :8080", query.Keyword) {
		return page, nil
	}
	page.Entries = []*cloudrunv1.LogEntry{{
		Uid:       "entry",
		PodUid:    cmp.Or(query.PodUID, "pod-a"),
		PodName:   "hello-00001-pod-a",
		Stream:    cloudrunv1.LogStream_LOG_STREAM_STDOUT,
		Timestamp: timestamppb.Now(),
		Message:   "server listening on :8080",
	}}
	return page, nil
}

func (r *transportRevisionRepo) WatchRevisionLogs(
	ctx context.Context,
	name cloudrunv1.RevisionName,
	catalogUID string,
	query biz.LogWatchQuery,
	onPoll func() error,
	send func(*cloudrunv1.LogEntry) error,
) error {
	r.active.Add(1)
	defer r.active.Add(-1)
	if onPoll != nil {
		if err := onPoll(); err != nil {
			return err
		}
	}
	page, err := r.ListRevisionLogs(ctx, name, catalogUID, biz.LogListQuery{Keyword: query.Keyword, PodUID: query.PodUID})
	if err != nil {
		return err
	}
	for _, entry := range page.Entries {
		if err := send(entry); err != nil {
			return err
		}
	}
	if query.Follow {
		<-ctx.Done()
	}
	return ctx.Err()
}

func (h *cloudRunHarness) issueToken(t *testing.T, actorType security.ActorType, subject, clientID string) string {
	t.Helper()
	now := time.Now().UTC()
	tok, err := h.signer.Sign(&authnjwt.AccessClaims{
		RegisteredClaims: jwtlib.RegisteredClaims{
			Issuer:    testIssuer,
			Subject:   subject,
			Audience:  jwtlib.ClaimStrings{testAudience},
			IssuedAt:  jwtlib.NewNumericDate(now),
			ExpiresAt: jwtlib.NewNumericDate(now.Add(10 * time.Minute)),
			ID:        uuid.NewString(),
		},
		ClientID:  clientID,
		TokenUse:  "access",
		ActorType: actorType,
	})
	require.NoError(t, err)
	return tok
}

func newCloudRunHarness(t *testing.T, logs *transportRevisionRepo) *cloudRunHarness {
	t.Helper()
	ctx := t.Context()

	dbName := "cloudrun_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	drv, err := entsql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared&_fk=1", dbName))
	require.NoError(t, err)
	entClient := entmodel.NewClient(entmodel.Driver(drv))
	require.NoError(t, entClient.Schema.Create(ctx))
	t.Cleanup(func() { _ = entClient.Close() })

	fga := newFakeCloudRunFGAServer(
		t,
		fgaTuple{User: "user:alice-editor", Relation: "editor", Object: "project:proj-alpha"},
		fgaTuple{User: "user:bob-viewer", Relation: "viewer", Object: "project:proj-alpha"},
		fgaTuple{User: "service_account:sa-ci", Relation: "editor", Object: "project:proj-alpha"},
		fgaTuple{User: "user:eve-other", Relation: "admin", Object: "project:proj-beta"},
		fgaTuple{User: "service:ops-inspector", Relation: "can_view_cloudrun", Object: "project:proj-alpha"},
	)
	authorizer, err := openfga.NewDefault(fga.client)
	require.NoError(t, err)

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	})
	signer, err := securityjwt.NewSigner(privPEM)
	require.NoError(t, err)
	pubDER, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	require.NoError(t, err)
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))

	verifier, err := securityjwt.NewFromConfig([]*jwtkeypb.VerificationKey{
		{
			Kid:    signer.KID(),
			Source: &jwtkeypb.VerificationKey_PublicKeyPem{PublicKeyPem: pubPEM},
		},
	})
	require.NoError(t, err)
	jwtAuthn, cleanupJWT, err := authnjwt.New(ctx, &jwtconfpb.JwtAuthnConfig{
		Issuer:   testIssuer,
		Audience: testAudience,
	}, authnjwt.WithVerifier(verifier))
	require.NoError(t, err)
	t.Cleanup(cleanupJWT)

	k8sBackend := newMinimalK8sBackend(t)
	localClusterSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-local",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "local",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
  - name: local
    cluster:
      server: %s
contexts:
  - name: local
    context:
      cluster: local
      user: bot
current-context: local
users:
  - name: bot
    user:
      token: test-token
`, k8sBackend.srv.URL)),
		},
	}
	disabledFallback := false
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool, cleanupPool, err := k8s.NewPool(
		ctx,
		&k8spb.Cluster{LocalFallback: &disabledFallback},
		logger,
		k8s.WithManagementClient(k8sfake.NewClientset(localClusterSecret)),
		k8s.WithClientOptions(k8s.WithRESTConfig(&rest.Config{Host: k8sBackend.srv.URL})),
	)
	require.NoError(t, err)
	t.Cleanup(cleanupPool)

	locHandler, err := data.NewLocationHandler(pool, nil)
	require.NoError(t, err)
	d, err := data.NewData(entClient, pool, nil, logger, nil)
	require.NoError(t, err)
	svcRepo, err := data.NewServiceRepo(d)
	require.NoError(t, err)
	revRepo, err := data.NewRevisionRepo(d)
	require.NoError(t, err)
	logs.RevisionRepo = revRepo
	svcUC, err := biz.NewServiceUsecase(svcRepo, nil)
	require.NoError(t, err)
	revUC, err := biz.NewRevisionUsecase(svcRepo, logs)
	require.NoError(t, err)

	locSvc, err := service.NewLocationService(locHandler)
	require.NoError(t, err)
	svcSvc, err := service.NewServiceService(svcUC)
	require.NoError(t, err)
	revSvc, err := service.NewRevisionService(revUC, authorizer)
	require.NoError(t, err)

	srvCfg := &serverv1.Server{}
	require.NoError(t, protojson.Unmarshal([]byte(`{
		"http": {
			"apiDocs": {"enable": true, "basePath": "/docs/cloudrun"},
			"listen": {"addr": "127.0.0.1:0", "timeout": "10s"}
		},
		"grpc": {
			"listen": {"addr": "127.0.0.1:0", "timeout": "10s"}
		}
	}`), srvCfg))

	hs, err := server.NewHTTPServer(srvCfg, &obsv1.Observability{}, nil, jwtAuthn, audit.Noop(), authorizer, locSvc, svcSvc, revSvc, logger)
	require.NoError(t, err)
	gs, err := server.NewGRPCServer(srvCfg, &obsv1.Observability{}, nil, jwtAuthn, audit.Noop(), authorizer, locSvc, svcSvc, revSvc, logger)
	require.NoError(t, err)

	httpEndpoint, err := hs.Endpoint()
	require.NoError(t, err)
	grpcEndpoint, err := gs.Endpoint()
	require.NoError(t, err)

	srvCtx, cancelSrv := context.WithCancel(context.Background())
	go func() { _ = hs.Start(srvCtx) }()
	go func() { _ = gs.Start(srvCtx) }()
	t.Cleanup(func() {
		cancelSrv()
		_ = hs.Stop(context.Background())
		_ = gs.Stop(context.Background())
	})

	conn, err := grpc.NewClient(grpcEndpoint.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return &cloudRunHarness{
		catalog:  entClient,
		httpBase: httpEndpoint.String(),
		httpSrv:  hs,
		revGRPC:  cloudrunv1.NewRevisionServiceClient(conn),
		svcGRPC:  cloudrunv1.NewServiceServiceClient(conn),
		signer:   signer,
	}
}

func TestRouteCollisionIsHTTPConflict(t *testing.T) {
	t.Parallel()
	h := newCloudRunHarness(t, &transportRevisionRepo{})
	ctx := t.Context()
	// Reserve this project's candidate host for another identity. It must not
	// be exposed as a duplicate of, or silently replaced by, the requested service.
	err := h.catalog.Service.Create().SetID("occupant").SetProjectID("other").SetLocationID("remote").
		SetServiceID("api").SetRouteCode(data.RouteCode("proj-alpha", "local")).SetEtag("original").Exec(ctx)
	require.NoError(t, err)
	token := h.issueToken(t, security.ActorTypeHuman, "alice-editor", "console")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.httpBase+"/v1/cloudrun/projects/proj-alpha/locations/local/services?serviceId=api",
		strings.NewReader(`{"template":{"container":{"image":"nginx:alpine"}}}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, res.Body.Close()) })
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusConflict, res.StatusCode, string(body))
	require.Contains(t, string(body), "SERVICE_ERROR_REASON_CONFLICT")
	require.NotContains(t, string(body), "occupant")
}

func TestDualTransportAuthAndStreamingGuard(t *testing.T) {
	t.Parallel()

	logs := &transportRevisionRepo{}
	h := newCloudRunHarness(t, logs)
	ctx := t.Context()

	editorTok := h.issueToken(t, security.ActorTypeHuman, "alice-editor", "console")
	viewerTok := h.issueToken(t, security.ActorTypeHuman, "bob-viewer", "console")
	saEditorTok := h.issueToken(t, security.ActorTypeServiceAccount, "sa-ci", "sa_sa-ci")
	crossProjTok := h.issueToken(t, security.ActorTypeHuman, "eve-other", "console")
	unauthSvcTok := h.issueToken(t, security.ActorTypeService, "unassigned-svc", "unassigned-svc")
	allowedSvcTok := h.issueToken(t, security.ActorTypeService, "ops-inspector", "ops-inspector")

	// 1. Health & OpenAPI docs endpoints are reachable.
	healthResp, err := http.Get(h.httpBase + "/healthz")
	require.NoError(t, err)
	_ = healthResp.Body.Close()
	require.Equal(t, http.StatusOK, healthResp.StatusCode)

	// 2. Unauthenticated HTTP call and internal service token on public HTTP (:20050) both get 401.
	for _, tok := range []string{"", unauthSvcTok} {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, h.httpBase+"/v1/cloudrun/projects/proj-alpha/locations", nil)
		require.NoError(t, reqErr)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		res, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		_ = res.Body.Close()
		require.Equal(t, http.StatusUnauthorized, res.StatusCode)
	}

	// 3. Viewer can list locations (200) but cannot CreateService (403); SA editor can CreateService (200) without echoing secrets!
	locReq, err := http.NewRequestWithContext(ctx, http.MethodGet, h.httpBase+"/v1/cloudrun/projects/proj-alpha/locations", nil)
	require.NoError(t, err)
	locReq.Header.Set("Authorization", "Bearer "+viewerTok)
	locRes, err := http.DefaultClient.Do(locReq)
	require.NoError(t, err)
	locBytes, _ := io.ReadAll(locRes.Body)
	_ = locRes.Body.Close()
	require.Equal(t, http.StatusOK, locRes.StatusCode)
	require.Contains(t, string(locBytes), "projects/proj-alpha/locations/local")
	require.Contains(t, string(locBytes), `"default_cpu":"0.5"`)
	require.Contains(t, string(locBytes), `"max_instance_count":"100"`)

	createBody := `{"template":{"container":{"image":"ghcr.io/acme/hello:v1","env":[{"name":"DB_PASS","secretValue":"top-secret-db-pass"}]}}}`
	viewerCreateReq, err := http.NewRequestWithContext(ctx, http.MethodPost, h.httpBase+"/v1/cloudrun/projects/proj-alpha/locations/local/services?serviceId=hello", bytes.NewBufferString(createBody))
	require.NoError(t, err)
	viewerCreateReq.Header.Set("Authorization", "Bearer "+viewerTok)
	viewerCreateReq.Header.Set("Content-Type", "application/json")
	viewerCreateRes, err := http.DefaultClient.Do(viewerCreateReq)
	require.NoError(t, err)
	_ = viewerCreateRes.Body.Close()
	require.Equal(t, http.StatusForbidden, viewerCreateRes.StatusCode)

	saCreateReq, err := http.NewRequestWithContext(ctx, http.MethodPost, h.httpBase+"/v1/cloudrun/projects/proj-alpha/locations/local/services?serviceId=hello", bytes.NewBufferString(createBody))
	require.NoError(t, err)
	saCreateReq.Header.Set("Authorization", "Bearer "+saEditorTok)
	saCreateReq.Header.Set("Content-Type", "application/json")
	saCreateRes, err := http.DefaultClient.Do(saCreateReq)
	require.NoError(t, err)
	createdJSON, _ := io.ReadAll(saCreateRes.Body)
	_ = saCreateRes.Body.Close()
	require.Equal(t, http.StatusOK, saCreateRes.StatusCode)
	require.NotContains(t, string(createdJSON), `"secretValue"`)
	require.NotContains(t, string(createdJSON), "top-secret-db-pass")
	require.Contains(t, string(createdJSON), `"hasSecret":true`)

	// 4. HTTP GetRevision and SSE WatchRevisionLogs coexist without route shadowing;
	// unauthenticated -> 401, cross-project user -> 403, authorized viewer/editor -> 200!
	getRevURL := h.httpBase + "/v1/cloudrun/projects/proj-alpha/locations/local/services/hello/revisions/hello-00001"
	getRevReq, err := http.NewRequestWithContext(ctx, http.MethodGet, getRevURL, nil)
	require.NoError(t, err)
	getRevReq.Header.Set("Authorization", "Bearer "+viewerTok)
	getRevRes, err := http.DefaultClient.Do(getRevReq)
	require.NoError(t, err)
	_ = getRevRes.Body.Close()
	require.Equal(t, http.StatusOK, getRevRes.StatusCode)
	for _, tc := range []struct {
		token string
		code  int
	}{{"", 401}, {crossProjTok, 403}, {viewerTok, 200}} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, getRevURL+"/logs", nil)
		require.NoError(t, err)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		response, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		require.NoError(t, err)
		require.Equal(t, tc.code, response.StatusCode, string(body))
		if tc.code == 200 {
			require.Contains(t, string(body), "server listening on :8080")
		} else {
			require.NotContains(t, string(body), "server listening on :8080")
		}
	}

	sseURL := h.httpBase + "/v1/cloudrun/projects/proj-alpha/locations/local/services/hello/revisions/hello-00001:watchLogs?follow=false"

	noAuthSSE, err := http.NewRequestWithContext(ctx, http.MethodGet, sseURL, nil)
	require.NoError(t, err)
	noAuthSSERes, err := http.DefaultClient.Do(noAuthSSE)
	require.NoError(t, err)
	_ = noAuthSSERes.Body.Close()
	require.Equal(t, http.StatusUnauthorized, noAuthSSERes.StatusCode)

	crossSSE, err := http.NewRequestWithContext(ctx, http.MethodGet, sseURL, nil)
	require.NoError(t, err)
	crossSSE.Header.Set("Authorization", "Bearer "+crossProjTok)
	crossSSERes, err := http.DefaultClient.Do(crossSSE)
	require.NoError(t, err)
	_ = crossSSERes.Body.Close()
	require.Equal(t, http.StatusForbidden, crossSSERes.StatusCode)

	okSSE, err := http.NewRequestWithContext(ctx, http.MethodGet, sseURL, nil)
	require.NoError(t, err)
	okSSE.Header.Set("Authorization", "Bearer "+editorTok)
	okSSE.Header.Set("Accept", "text/event-stream")
	okSSERes, err := http.DefaultClient.Do(okSSE)
	require.NoError(t, err)
	var sseBody strings.Builder
	sc := bufio.NewScanner(okSSERes.Body)
	for sc.Scan() {
		sseBody.WriteString(sc.Text() + "\n")
	}
	_ = okSSERes.Body.Close()
	require.Equal(t, http.StatusOK, okSSERes.StatusCode)
	require.Contains(t, sseBody.String(), "server listening on :8080")

	// Disconnecting a silent follow stream must immediately cancel the reader.
	followSSEURL := h.httpBase + "/v1/cloudrun/projects/proj-alpha/locations/local/services/hello/revisions/hello-00001:watchLogs?follow=true"
	followCtx, cancelFollowSSE := context.WithCancel(ctx)
	followReq, err := http.NewRequestWithContext(followCtx, http.MethodGet, followSSEURL, nil)
	require.NoError(t, err)
	followReq.Header.Set("Authorization", "Bearer "+editorTok)
	followReq.Header.Set("Accept", "text/event-stream")
	followRes, err := http.DefaultClient.Do(followReq)
	require.NoError(t, err)
	followScanner := bufio.NewScanner(followRes.Body)
	gotLiveFrame := false
	for followScanner.Scan() {
		if strings.Contains(followScanner.Text(), "server listening on :8080") {
			gotLiveFrame = true
			break
		}
	}
	require.True(t, gotLiveFrame)
	require.Equal(t, int32(1), logs.active.Load())

	_ = followRes.Body.Close()
	cancelFollowSSE()
	require.Eventually(t, func() bool {
		return logs.active.Load() == 0
	}, 2*time.Second, 10*time.Millisecond)

	// 5. gRPC Stream (:20051) WatchRevisionLogs security guard:
	// - No token -> codes.Unauthenticated (401)
	// - Tenant human token on gRPC port -> codes.Unauthenticated (401)
	// - Valid ServiceClaims without project permission -> codes.PermissionDenied (403)
	// - Valid ServiceClaims with can_view_cloudrun -> streams LogEntry entries!
	revResource := "projects/proj-alpha/locations/local/services/hello/revisions/hello-00001"
	followFalse := false
	watchReq := &cloudrunv1.WatchRevisionLogsRequest{
		Name:   revResource,
		Follow: &followFalse,
	}

	streamNoAuth, err := h.revGRPC.WatchRevisionLogs(ctx, watchReq)
	require.NoError(t, err)
	_, err = streamNoAuth.Recv()
	require.Equal(t, codes.Unauthenticated, status.Code(err))

	humanMD := metadata.Pairs("authorization", "Bearer "+editorTok)
	streamHuman, err := h.revGRPC.WatchRevisionLogs(metadata.NewOutgoingContext(ctx, humanMD), watchReq)
	require.NoError(t, err)
	_, err = streamHuman.Recv()
	require.Equal(t, codes.Unauthenticated, status.Code(err))

	unauthSvcMD := metadata.Pairs("authorization", "Bearer "+unauthSvcTok)
	streamDenied, err := h.revGRPC.WatchRevisionLogs(metadata.NewOutgoingContext(ctx, unauthSvcMD), watchReq)
	require.NoError(t, err)
	_, err = streamDenied.Recv()
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	allowedSvcMD := metadata.Pairs("authorization", "Bearer "+allowedSvcTok)
	_, err = h.revGRPC.ListRevisionLogs(metadata.NewOutgoingContext(ctx, unauthSvcMD), &cloudrunv1.ListRevisionLogsRequest{Parent: revResource})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	page, err := h.revGRPC.ListRevisionLogs(metadata.NewOutgoingContext(ctx, allowedSvcMD), &cloudrunv1.ListRevisionLogsRequest{Parent: revResource})
	require.NoError(t, err)
	require.Len(t, page.Entries, 1)
	require.Equal(t, "pod-a", page.Entries[0].PodUid)
	streamAllowed, err := h.revGRPC.WatchRevisionLogs(metadata.NewOutgoingContext(ctx, allowedSvcMD), watchReq)
	require.NoError(t, err)
	firstEntry, err := streamAllowed.Recv()
	require.NoError(t, err)
	require.Equal(t, "hello-00001-pod-a", firstEntry.GetPodName())
	require.Equal(t, "server listening on :8080", firstEntry.GetMessage())

	// No matching output: the client must receive an SSE handshake and no
	// synthetic application event before the browser's connection timeout.
	quietCtx, stopQuiet := context.WithTimeout(ctx, 2*time.Second)
	defer stopQuiet()
	quietReq, err := http.NewRequestWithContext(quietCtx, http.MethodGet, followSSEURL+"&keyword=no-match", nil)
	require.NoError(t, err)
	quietReq.Header = followReq.Header.Clone()
	quietRes, err := http.DefaultClient.Do(quietReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, quietRes.StatusCode)
	require.Contains(t, quietRes.Header.Get("Content-Type"), "text/event-stream")
	firstLine, err := bufio.NewReader(quietRes.Body).ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(firstLine, ":"), firstLine)
	require.NoError(t, h.httpSrv.Stop(ctx))
	_, err = io.Copy(io.Discard, quietRes.Body)
	require.NoError(t, err)
	require.NoError(t, quietCtx.Err())
	_ = quietRes.Body.Close()
	require.Eventually(t, func() bool { return logs.active.Load() == 0 }, 2*time.Second, 10*time.Millisecond)
}
