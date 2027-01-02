package data_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/devops/service/internal/data"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestDeploymentRepoViaArgoCDServerAPI(t *testing.T) {
	const (
		projectID  = "01a2643d-51fe-7d22-b818-23bddb9903a8"
		prodEnvUID = types.UID("env-uid-prod-1")
		edgeEnvUID = types.UID("env-uid-edge-2")
		appAUID    = types.UID("app-uid-alpha")
		appBUID    = types.UID("app-uid-beta")
		serviceJWT = "oidc-devops-m2m-jwt-for-argocd"
	)

	projectNS, err := ns.DevOps.Name(projectID)
	require.NoError(t, err)
	prodTargetNS, err := ns.DevOpsCD.Name(projectID, "prod")
	require.NoError(t, err)
	edgeTargetNS, err := ns.DevOpsCD.Name(projectID, "edge")
	require.NoError(t, err)

	argoNameAProd := ns.ArgoApplicationName(projectID, "app-a", "prod")
	argoNameAEdge := ns.ArgoApplicationName(projectID, "app-a", "edge")
	argoNameBProd := ns.ArgoApplicationName(projectID, "app-b", "prod")

	// 1. Mock Plateau Identity OAuth2 client_credentials endpoint.
	var tokenIssues atomic.Int32
	idpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/token" {
			http.NotFound(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "devops" || pass != "dev-devops-oidc-client-secret-32bytes" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		tokenIssues.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": serviceJWT,
			"token_type":   "Bearer",
			"expires_in":   300,
		})
	}))
	t.Cleanup(idpSrv.Close)

	// 2. Mock argocd-server ApplicationService API requiring "Authorization: Bearer <serviceJWT>".
	argoAProdPayload := map[string]any{
		"metadata": map[string]any{
			"name":      argoNameAProd,
			"namespace": ns.DefaultArgoCDNamespace,
			"labels": map[string]string{
				ns.LabelProjectNamespace: projectNS,
				ns.LabelApplicationName:  "app-a",
				ns.LabelEnv:              "prod",
			},
			"annotations": map[string]string{
				k8s.AnnotationOwnerUID: string(appAUID),
				ns.AnnotationEnvUID:    string(prodEnvUID),
			},
		},
		"status": map[string]any{
			"sync":   map[string]any{"status": "Synced", "revision": "9f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c"},
			"health": map[string]any{"status": "Degraded"},
			"summary": map[string]any{
				"images":       []string{"registry.plateau.localhost/" + projectID + "/app-a:v2", "registry.plateau.localhost/" + projectID + "/envoy:1.31"},
				"externalURLs": []string{"https://app-a.example.com"},
			},
			"operationState": map[string]any{
				"phase":      "Failed",
				"message":    "one or more objects failed to apply",
				"finishedAt": "2026-12-31T10:01:00Z",
				"syncResult": map[string]any{
					"revision": "9f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c",
					"resources": []any{
						map[string]any{
							"group":     "rbac.authorization.k8s.io",
							"version":   "v1",
							"kind":      "Role",
							"namespace": prodTargetNS,
							"name":      "app-a-forbidden-role",
							"status":    "SyncFailed",
							"message":   "Resource Role is not permitted in AppProject",
						},
					},
				},
			},
			"resources": []any{
				map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": prodTargetNS, "name": "app-a", "status": "Synced", "health": map[string]any{"status": "Degraded"}},
				map[string]any{"group": "", "version": "v1", "kind": "Service", "namespace": prodTargetNS, "name": "app-a-svc", "status": "Synced", "health": map[string]any{"status": "Healthy"}},
				map[string]any{"group": "", "version": "v1", "kind": "ConfigMap", "namespace": prodTargetNS, "name": "app-a-config", "status": "Synced"},
				map[string]any{"group": "", "version": "v1", "kind": "Secret", "namespace": prodTargetNS, "name": "app-a-secret", "status": "Synced"},
				map[string]any{"group": "gateway.networking.k8s.io", "version": "v1", "kind": "HTTPRoute", "namespace": prodTargetNS, "name": "app-a-route", "status": "Synced", "health": map[string]any{"status": "Healthy"}},
			},
			"history": []any{
				map[string]any{"id": 1, "revision": "1111111111111111111111111111111111111111", "deployedAt": "2026-12-31T09:50:00Z"},
			},
		},
	}

	argoAEdgePayload := map[string]any{
		"metadata": map[string]any{
			"name":      argoNameAEdge,
			"namespace": ns.DefaultArgoCDNamespace,
			"labels": map[string]string{
				ns.LabelProjectNamespace: projectNS,
				ns.LabelApplicationName:  "app-a",
				ns.LabelEnv:              "edge",
			},
			"annotations": map[string]string{
				k8s.AnnotationOwnerUID: string(appAUID),
				ns.AnnotationEnvUID:    string(edgeEnvUID),
			},
		},
		"status": map[string]any{
			"sync":   map[string]any{"status": "Unknown"},
			"health": map[string]any{"status": "Unknown"},
			"conditions": []any{
				map[string]any{"type": "ComparisonError", "message": "Failed to load live state: dial tcp 10.0.9.9:6443: connect: connection refused"},
			},
		},
	}

	argoBProdPayload := map[string]any{
		"metadata": map[string]any{
			"name":      argoNameBProd,
			"namespace": ns.DefaultArgoCDNamespace,
			"labels": map[string]string{
				ns.LabelProjectNamespace: projectNS,
				ns.LabelApplicationName:  "app-b",
				ns.LabelEnv:              "prod",
			},
			"annotations": map[string]string{
				k8s.AnnotationOwnerUID: string(appBUID),
				ns.AnnotationEnvUID:    string(prodEnvUID),
			},
		},
		"status": map[string]any{
			"sync":   map[string]any{"status": "Synced", "revision": "bbbbbb1234567890"},
			"health": map[string]any{"status": "Healthy"},
		},
	}

	argoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+serviceJWT {
			http.Error(w, `{"error":"unauthenticated"}`, http.StatusUnauthorized)
			return
		}
		writeJSON := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}

		switch r.URL.Path {
		case "/api/v1/applications":
			require.Equal(t, projectNS, r.URL.Query().Get("projects"))
			writeJSON(http.StatusOK, map[string]any{
				"items": []any{argoAProdPayload, argoAEdgePayload, argoBProdPayload},
			})

		case "/api/v1/applications/" + argoNameAProd:
			writeJSON(http.StatusOK, argoAProdPayload)

		case "/api/v1/applications/" + argoNameAProd + "/resource-tree":
			writeJSON(http.StatusOK, map[string]any{
				"nodes": []any{
					map[string]any{
						"group": "apps", "version": "v1", "kind": "Deployment",
						"namespace": prodTargetNS, "name": "app-a", "uid": "uid-dep-a",
						"health": map[string]any{"status": "Degraded", "message": "ReplicaSet has timed out progressing"},
						"images": []string{"registry.plateau.localhost/" + projectID + "/app-a:v2"},
					},
					map[string]any{
						"group": "apps", "version": "v1", "kind": "ReplicaSet",
						"namespace": prodTargetNS, "name": "app-a-9f8e7d", "uid": "uid-rs-a-new",
						"parentRefs": []any{map[string]any{"group": "apps", "kind": "Deployment", "name": "app-a", "uid": "uid-dep-a"}},
						"health":     map[string]any{"status": "Progressing"},
						"images":     []string{"registry.plateau.localhost/" + projectID + "/app-a:v2"},
					},
					map[string]any{
						"group": "", "version": "v1", "kind": "Pod",
						"namespace": prodTargetNS, "name": "app-a-9f8e7d-crash", "uid": "uid-pod-a-crash",
						"parentRefs": []any{map[string]any{"group": "apps", "kind": "ReplicaSet", "name": "app-a-9f8e7d", "uid": "uid-rs-a-new"}},
						"health":     map[string]any{"status": "Degraded", "message": "back-off restarting failed container"},
						"info": []any{
							map[string]any{"name": "Status Reason", "value": "CrashLoopBackOff"},
							map[string]any{"name": "Containers", "value": "1/2"},
							map[string]any{"name": "Restart Count", "value": "4"},
						},
					},
					map[string]any{
						"group": "", "version": "v1", "kind": "Pod",
						"namespace": prodTargetNS, "name": "app-a-9f8e7d-pulling", "uid": "uid-pod-a-pulling",
						"parentRefs": []any{map[string]any{"group": "apps", "kind": "ReplicaSet", "name": "app-a-9f8e7d", "uid": "uid-rs-a-new"}},
						"health":     map[string]any{"status": "Progressing"},
						"info":       []any{map[string]any{"name": "Status Reason", "value": "ContainerCreating"}},
					},
					map[string]any{
						"group": "", "version": "v1", "kind": "Service",
						"namespace": prodTargetNS, "name": "app-a-svc", "uid": "uid-svc-a",
						"health": map[string]any{"status": "Healthy"},
					},
					map[string]any{
						"group": "", "version": "v1", "kind": "ConfigMap",
						"namespace": prodTargetNS, "name": "app-a-config", "uid": "uid-cm-a",
					},
					map[string]any{
						"group": "", "version": "v1", "kind": "Secret",
						"namespace": prodTargetNS, "name": "app-a-secret", "uid": "uid-sec-a",
					},
					map[string]any{
						"group": "gateway.networking.k8s.io", "version": "v1", "kind": "HTTPRoute",
						"namespace": prodTargetNS, "name": "app-a-route", "uid": "uid-hr-a",
						"health": map[string]any{"status": "Healthy"},
					},
				},
			})

		case "/api/v1/applications/" + argoNameAProd + "/resource":
			kind := r.URL.Query().Get("kind")
			resName := r.URL.Query().Get("resourceName")
			switch {
			case kind == "Secret" && resName == "app-a-secret":
				manifestObj := map[string]any{
					"apiVersion": "v1",
					"kind":       "Secret",
					"metadata": map[string]any{
						"name":          "app-a-secret",
						"namespace":     prodTargetNS,
						"managedFields": []any{map[string]any{"manager": "argocd"}},
						"annotations": map[string]any{
							"kubectl.kubernetes.io/last-applied-configuration": `{"data":{"DB_PASSWORD":"PLAIN"}}`,
						},
					},
					"data":       map[string]any{"DB_PASSWORD": "++++++++", "API_KEY": "RAW-IF-ANY"},
					"stringData": map[string]any{"RAW_TOKEN": "NEVER-LEAK"},
				}
				raw, _ := json.Marshal(manifestObj)
				writeJSON(http.StatusOK, map[string]any{"manifest": string(raw)})

			case kind == "ConfigMap" && resName == "app-a-config":
				raw, _ := json.Marshal(map[string]any{
					"apiVersion": "v1",
					"kind":       "ConfigMap",
					"metadata":   map[string]any{"name": "app-a-config", "namespace": prodTargetNS},
					"data":       map[string]any{"LOG_LEVEL": "info"},
				})
				writeJSON(http.StatusOK, map[string]any{"manifest": string(raw)})

			case kind == "HTTPRoute" && resName == "app-a-route":
				raw, _ := json.Marshal(map[string]any{
					"apiVersion": "gateway.networking.k8s.io/v1",
					"kind":       "HTTPRoute",
					"metadata":   map[string]any{"name": "app-a-route", "namespace": prodTargetNS},
					"spec":       map[string]any{"hostnames": []string{"gateway-a.example.com"}},
				})
				writeJSON(http.StatusOK, map[string]any{"manifest": string(raw)})

			case kind == "Pod" && (resName == "app-a-9f8e7d-crash" || resName == "app-a-9f8e7d-pulling"):
				restarts := int32(0)
				if resName == "app-a-9f8e7d-crash" {
					restarts = 4
				}
				podObj := corev1.Pod{
					TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
					ObjectMeta: metav1.ObjectMeta{Name: resName, Namespace: prodTargetNS},
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "web"}, {Name: "sidecar"}},
					},
					Status: corev1.PodStatus{
						ContainerStatuses: []corev1.ContainerStatus{{Name: "web", RestartCount: restarts}},
					},
				}
				raw, _ := json.Marshal(podObj)
				writeJSON(http.StatusOK, map[string]any{"manifest": string(raw)})

			default:
				http.NotFound(w, r)
			}

		case "/api/v1/applications/" + argoNameAProd + "/events":
			now := metav1.NewTime(time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC))
			writeJSON(http.StatusOK, corev1.EventList{
				Items: []corev1.Event{{
					Type:          corev1.EventTypeWarning,
					Reason:        "BackOff",
					Message:       "Back-off restarting failed container web in pod on node 10.24.1.9:10250",
					Count:         4,
					LastTimestamp: now,
				}},
			})

		case "/api/v1/applications/" + argoNameAProd + "/pods/app-a-9f8e7d-crash/logs":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("previous") == "true" {
				_, _ = w.Write([]byte(
					`{"result":{"content":"panic: missing DATABASE_URL","timeStampStr":"2026-12-31T10:00:01Z"}}` + "\n" +
						`{"result":{"content":"","last":true}}` + "\n",
				))
				return
			}
			_, _ = fmt.Fprintf(
				w,
				`{"result":{"content":"listening container=%s","timeStampStr":"2026-12-31T10:00:05Z","last":true}}`+"\n",
				r.URL.Query().Get("container"),
			)

		case "/api/v1/applications/" + argoNameAProd + "/pods/app-a-9f8e7d-pulling/logs":
			writeJSON(http.StatusBadRequest, map[string]any{
				"code":    3,
				"message": "container web is waiting to start: ContainerCreating",
			})

		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(argoSrv.Close)

	// 3. Management-cluster fake K8s client (only pdo-* Namespace + CRDs; zero workload cluster K8s access needed!).
	mgmtClientset := k8sfake.NewClientset()
	_, err = ns.DevOps.Ensure(t.Context(), mgmtClientset, projectID, "")
	require.NoError(t, err)

	pool, poolCleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)},
		nil,
		k8s.WithManagementClient(mgmtClientset),
	)
	require.NoError(t, err)
	t.Cleanup(poolCleanup)

	scheme, err := data.NewScheme()
	require.NoError(t, err)

	autoSyncTrue := true
	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(
			&devopsv1alpha1.RepoConn{
				ObjectMeta: metav1.ObjectMeta{Name: "gitops-repo", Namespace: projectNS, UID: "conn-uid-1"},
				Spec:       devopsv1alpha1.RepoConnSpec{DisplayName: "GitOps Repo", RepoURL: "https://git.plateau.localhost/demo/gitops"},
			},
			&devopsv1alpha1.Env{
				ObjectMeta: metav1.ObjectMeta{Name: "prod", Namespace: projectNS, UID: prodEnvUID},
				Spec:       devopsv1alpha1.EnvSpec{DisplayName: "Production", Location: "local"},
				Status:     devopsv1alpha1.EnvStatus{TargetNamespace: prodTargetNS},
			},
			&devopsv1alpha1.Env{
				ObjectMeta: metav1.ObjectMeta{Name: "edge", Namespace: projectNS, UID: edgeEnvUID},
				Spec:       devopsv1alpha1.EnvSpec{DisplayName: "Edge Cluster", Location: "edge-1"},
				Status:     devopsv1alpha1.EnvStatus{TargetNamespace: edgeTargetNS},
			},
			&devopsv1alpha1.Application{
				ObjectMeta: metav1.ObjectMeta{Name: "app-a", Namespace: projectNS, UID: appAUID},
				Spec: devopsv1alpha1.ApplicationSpec{
					DisplayName: "Alpha Service",
					Delivery: &devopsv1alpha1.DeliverySpec{
						Targets: []devopsv1alpha1.DeliveryTarget{
							{Env: "prod", ConnRef: "gitops-repo", TargetRevision: "main", Path: "apps/alpha/prod", AutoSync: &autoSyncTrue},
							{Env: "edge", ConnRef: "gitops-repo", TargetRevision: "main", Path: "apps/alpha/edge", AutoSync: &autoSyncTrue},
						},
					},
				},
			},
			&devopsv1alpha1.Application{
				ObjectMeta: metav1.ObjectMeta{Name: "app-b", Namespace: projectNS, UID: appBUID},
				Spec: devopsv1alpha1.ApplicationSpec{
					DisplayName: "Beta Service",
					Delivery: &devopsv1alpha1.DeliverySpec{
						Targets: []devopsv1alpha1.DeliveryTarget{
							{Env: "prod", ConnRef: "gitops-repo", TargetRevision: "main", Path: "apps/beta/prod", AutoSync: &autoSyncTrue},
						},
					},
				},
			},
		).
		Build()

	d, err := data.NewData(pool, cl, &conf.Devops{
		ArgocdPublicUrl:   proto.String("https://argocd.plateau.localhost"),
		ArgocdInternalUrl: proto.String(argoSrv.URL),
	}, nil)
	require.NoError(t, err)

	argoClient, argoCleanup, err := data.NewArgoCDClient(d, &oidcpb.OIDCClient{
		Issuer:       proto.String(idpSrv.URL),
		ClientId:     proto.String("devops"),
		ClientSecret: proto.String("dev-devops-oidc-client-secret-32bytes"),
	}, nil, nil, nil)
	require.NoError(t, err)
	t.Cleanup(argoCleanup)

	repo, err := data.NewDeploymentRepo(d, argoClient)
	require.NoError(t, err)
	uc := biz.NewDeploymentUsecase(repo)

	plan := corecrud.MustBuildResourcePlan[*devopsv1.Deployment](devopsv1.DeploymentCRUDDescriptor())
	listQ, err := plan.PrepareList(corecrud.ListInput{
		Collection: "projects/" + projectID + "/applications/-/deployments",
	})
	require.NoError(t, err)

	// 1. Wildcard ListDeployments across project: edge degrades locally while prod stays intact.
	allPage, err := uc.ListDeployments(t.Context(), devopsv1.NewApplicationName(projectID, "-"), "", listQ)
	require.NoError(t, err)
	allDeps := allPage.Items()
	require.Len(t, allDeps, 3)
	require.Equal(t, int32(1), tokenIssues.Load(), "OIDC service token must be cached and reused")

	require.Equal(t, "edge", allDeps[0].GetEnv())
	require.True(t, allDeps[0].GetClusterUnreachable())

	require.Equal(t, "prod", allDeps[1].GetEnv())
	require.False(t, allDeps[1].GetClusterUnreachable())
	require.Equal(t, devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNC_FAILED, allDeps[1].GetSyncState())
	require.Equal(t, devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_DEGRADED, allDeps[1].GetHealthState())
	require.Contains(t, allDeps[1].GetExternalUrls(), "https://app-a.example.com")

	// 2. GetDeployment assembles Argo CD's resource-tree (Deployment -> ReplicaSet -> Pod + rejected Role) cleanly.
	appADep := devopsv1.NewDeploymentName(projectID, "app-a", "prod")
	detail, err := uc.GetDeployment(t.Context(), appADep)
	require.NoError(t, err)
	require.Contains(t, detail.GetInternalUrls(), "http://app-a-svc")
	require.Contains(t, detail.GetExternalUrls(), "https://gateway-a.example.com")
	require.Len(t, detail.GetHistory(), 2)

	var crashPod, rejectedRole *devopsv1.DeploymentResource
	for _, item := range detail.GetResources() {
		if item.GetKind() == "Pod" && item.GetResourceName() == "app-a-9f8e7d-crash" {
			crashPod = item
		}
		if item.GetKind() == "Role" && item.GetResourceName() == "app-a-forbidden-role" {
			rejectedRole = item
		}
	}
	require.NotNil(t, crashPod)
	require.Equal(t, int32(2), crashPod.GetDepth())
	require.Equal(t, "uid-rs-a-new", crashPod.GetParentUid())
	require.True(t, crashPod.GetHasPreviousLogs())
	require.Contains(t, crashPod.GetSummary(), "CrashLoopBackOff")

	require.NotNil(t, rejectedRole)
	require.False(t, rejectedRole.GetLiveExists())
	require.Equal(t, devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNC_FAILED, rejectedRole.GetSyncState())

	// 3. Co-tenant isolation: inspecting or streaming logs of a resource/Pod NOT in app-a's Argo tree returns ErrNotFound!
	_, err = uc.InspectDeploymentResource(t.Context(), appADep, biz.DeploymentResourceKey{
		Kind:         "Secret",
		ResourceName: "app-b-secret",
	})
	require.ErrorIs(t, err, biz.ErrNotFound)

	err = uc.WatchDeploymentLogs(
		t.Context(),
		appADep,
		"app-b-pod-0",
		"web",
		false,
		nil,
		nil,
		nil,
		func(*devopsv1.WatchDeploymentLogsResponse) error { return nil },
	)
	require.ErrorIs(t, err, biz.ErrNotFound)

	// 4. Secret redaction & Pod container extraction via InspectDeploymentResource.
	secInspect, err := uc.InspectDeploymentResource(t.Context(), appADep, biz.DeploymentResourceKey{
		Kind:         "Secret",
		ResourceName: "app-a-secret",
	})
	require.NoError(t, err)
	require.Contains(t, secInspect.GetLiveManifestYaml(), "DB_PASSWORD: <redacted>")
	require.Contains(t, secInspect.GetLiveManifestYaml(), "API_KEY: <redacted>")
	require.Contains(t, secInspect.GetLiveManifestYaml(), "RAW_TOKEN: <redacted>")
	require.NotContains(t, secInspect.GetLiveManifestYaml(), "RAW-IF-ANY")
	require.NotContains(t, secInspect.GetLiveManifestYaml(), "NEVER-LEAK")
	require.NotContains(t, secInspect.GetLiveManifestYaml(), "managedFields")
	require.NotContains(t, secInspect.GetLiveManifestYaml(), "last-applied-configuration")

	podInspect, err := uc.InspectDeploymentResource(t.Context(), appADep, biz.DeploymentResourceKey{
		Kind:         "Pod",
		ResourceName: "app-a-9f8e7d-crash",
	})
	require.NoError(t, err)
	require.Equal(t, []string{"web", "sidecar"}, podInspect.GetContainers())
	require.True(t, podInspect.GetHasPreviousLogs())
	require.Len(t, podInspect.GetEvents(), 1)
	require.Contains(t, podInspect.GetEvents()[0].GetMessage(), "<redacted-ip>")
	require.NotContains(t, podInspect.GetEvents()[0].GetMessage(), "10.24.1.9")

	// 5. WatchDeploymentLogs via Argo CD NDJSON stream: previous crash output, container selection, and waiting-container graceful EOF.
	var prevLines []string
	var sawEOF bool
	err = uc.WatchDeploymentLogs(
		t.Context(),
		appADep,
		"app-a-9f8e7d-crash",
		"web",
		true,
		nil,
		nil,
		nil,
		func(chunk *devopsv1.WatchDeploymentLogsResponse) error {
			prevLines = append(prevLines, chunk.GetLines()...)
			if chunk.GetEof() {
				sawEOF = true
			}
			return nil
		},
	)
	require.NoError(t, err)
	require.True(t, sawEOF)
	require.Contains(t, strings.Join(prevLines, "\n"), "2026-12-31T10:00:01Z panic: missing DATABASE_URL")

	followFalse := false
	var liveLines []string
	err = uc.WatchDeploymentLogs(
		t.Context(),
		appADep,
		"app-a-9f8e7d-crash",
		"sidecar",
		false,
		&followFalse,
		nil,
		nil,
		func(chunk *devopsv1.WatchDeploymentLogsResponse) error {
			liveLines = append(liveLines, chunk.GetLines()...)
			return nil
		},
	)
	require.NoError(t, err)
	require.Contains(t, strings.Join(liveLines, "\n"), "listening container=sidecar")

	var waitingEOF bool
	err = uc.WatchDeploymentLogs(
		t.Context(),
		appADep,
		"app-a-9f8e7d-pulling",
		"web",
		false,
		&followFalse,
		nil,
		nil,
		func(chunk *devopsv1.WatchDeploymentLogsResponse) error {
			if chunk.GetEof() {
				waitingEOF = true
			}
			return nil
		},
	)
	require.NoError(t, err)
	require.True(t, waitingEOF)
}
