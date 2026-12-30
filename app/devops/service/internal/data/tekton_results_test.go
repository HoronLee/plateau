package data

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestTektonResultsClientTLSTrustAndRecordDecoding(t *testing.T) {
	namespace, err := ns.DevOpsCI.Name("demo-shop")
	require.NoError(t, err)
	prJSON := `{
		"apiVersion": "tekton.dev/v1",
		"kind": "PipelineRun",
		"metadata": {
			"name": "hello-push-abcde",
			"namespace": "` + namespace + `",
			"uid": "11111111-2222-3333-4444-555555555555",
			"creationTimestamp": "2026-12-24T01:00:00Z",
			"annotations": {
				"pipelinesascode.tekton.dev/original-prname": "hello-push",
				"pipelinesascode.tekton.dev/sha": "deadbeef1234"
			}
		},
		"status": {
			"conditions": [{"type": "Succeeded", "status": "True", "reason": "Succeeded"}]
		}
	}`
	encodedPR := base64.StdEncoding.EncodeToString([]byte(prJSON))

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/results.tekton.dev/v1alpha2/parents/" + namespace + "/results/-/records":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"records": []map[string]any{
					{
						"name": namespace + "/results/11111111-2222-3333-4444-555555555555/records/11111111-2222-3333-4444-555555555555",
						"uid":  "11111111-2222-3333-4444-555555555555",
						"data": map[string]any{
							"type":  "tekton.dev/v1.PipelineRun",
							"value": encodedPR,
						},
					},
				},
			})
		case "/apis/results.tekton.dev/v1alpha2/parents/" + namespace + "/results/11111111-2222-3333-4444-555555555555/records/11111111-2222-3333-4444-555555555555":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": namespace + "/results/11111111-2222-3333-4444-555555555555/records/11111111-2222-3333-4444-555555555555",
				"uid":  "11111111-2222-3333-4444-555555555555",
				"data": map[string]any{
					"type":  "tekton.dev/v1.PipelineRun",
					"value": encodedPR,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: srv.Certificate().Raw,
	})

	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)},
		nil,
		k8s.WithManagementClient(k8sfake.NewClientset()),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	scheme, err := NewScheme()
	require.NoError(t, err)
	tlsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tekton-results-tls",
			Namespace: "tekton-pipelines",
		},
		Data: map[string][]byte{"tls.crt": certPEM},
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tlsSecret).Build()

	cfg := &conf.Devops{
		TektonResultsUrl: proto.String(srv.URL),
	}
	d, err := NewData(pool, cl, cfg, nil)
	require.NoError(t, err)

	client, err := NewTektonResultsClient(d)
	require.NoError(t, err)

	// List decodes PipelineRun strictly trusting tls.crt from K8s Secret.
	items, degraded := client.ListPipelineRuns(t.Context(), namespace)
	require.False(t, degraded)
	require.Len(t, items, 1)
	require.Equal(t, "11111111-2222-3333-4444-555555555555", string(items[0].GetUID()))
	require.Equal(t, "hello-push-abcde", items[0].GetName())

	// Direct Get by UID works cleanly.
	single, err := client.GetPipelineRun(t.Context(), namespace, "11111111-2222-3333-4444-555555555555")
	require.NoError(t, err)
	require.Equal(t, "hello-push-abcde", single.GetName())

	// Explicit CA file override works too.
	caFile := filepath.Join(t.TempDir(), "results-ca.crt")
	require.NoError(t, os.WriteFile(caFile, certPEM, 0o600))
	cfgFile := &conf.Devops{
		TektonResultsUrl:    proto.String(srv.URL),
		TektonResultsCaPath: proto.String(caFile),
	}
	dFile, err := NewData(pool, fake.NewClientBuilder().WithScheme(scheme).Build(), cfgFile, nil)
	require.NoError(t, err)
	fileClient, err := NewTektonResultsClient(dFile)
	require.NoError(t, err)
	fileItems, fileDegraded := fileClient.ListPipelineRuns(t.Context(), namespace)
	require.False(t, fileDegraded)
	require.Len(t, fileItems, 1)

	// Missing TLS secret causes graceful degradation on List without panicking.
	dBroken, err := NewData(pool, fake.NewClientBuilder().WithScheme(scheme).Build(), cfg, nil)
	require.NoError(t, err)
	brokenClient, err := NewTektonResultsClient(dBroken)
	require.NoError(t, err)
	brokenItems, brokenDegraded := brokenClient.ListPipelineRuns(t.Context(), namespace)
	require.True(t, brokenDegraded)
	require.Empty(t, brokenItems)
}

func TestTektonResultsClientPagination(t *testing.T) {
	namespace, err := ns.DevOpsCI.Name("demo-shop")
	require.NoError(t, err)
	for _, tc := range []struct {
		name       string
		nextTokens []string
		lastStatus int
		degraded   bool
	}{
		{"six pages", []string{"two", "three", "four", "five", "six", ""}, http.StatusOK, false},
		{"repeated token", []string{"a", "a"}, http.StatusOK, true},
		{"token cycle", []string{"a", "b", "a"}, http.StatusOK, true},
		{"unavailable continuation", []string{"a", ""}, http.StatusServiceUnavailable, true},
		{"missing continuation", []string{"a", ""}, http.StatusNotFound, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pages atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/apis/results.tekton.dev/v1alpha2/parents/"+namespace+"/results/-/records" {
					http.NotFound(w, r) // Force Get to use the archive scan.
					return
				}
				page := int(pages.Add(1))
				if page > len(tc.nextTokens) {
					t.Errorf("unexpected request for page %d", page)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				if page > 1 && r.URL.Query().Get("page_token") != tc.nextTokens[page-2] {
					t.Errorf("incorrect continuation token for page %d", page)
				}
				if page == len(tc.nextTokens) && tc.lastStatus != http.StatusOK {
					w.WriteHeader(tc.lastStatus)
					return
				}
				var rec tektonResultsRecord
				rec.Name = fmt.Sprintf("%s/results/run-%d/records/run-%d", namespace, page, page)
				rec.Data.Value = base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf(`{"metadata":{"namespace":%q,"uid":"run-%d"}}`, namespace, page)))
				tokenField := "nextPageToken"
				if page == 2 {
					tokenField = "next_page_token"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"records":  []tektonResultsRecord{rec},
					tokenField: tc.nextTokens[page-1],
				})
			}))
			t.Cleanup(srv.Close)
			client := &TektonResultsClient{baseURL: srv.URL, data: &Data{log: slog.Default()}}

			items, degraded := client.ListPipelineRuns(t.Context(), namespace)
			require.Equal(t, tc.degraded, degraded)
			require.Equal(t, len(tc.nextTokens), int(pages.Load()))
			if degraded {
				require.Empty(t, items)
			} else {
				require.Len(t, items, 6)
				require.Equal(t, "run-6", string(items[5].GetUID()))
			}

			pages.Store(0)
			item, err := client.GetPipelineRun(t.Context(), namespace, "run-6")
			if tc.degraded {
				require.ErrorIs(t, err, biz.ErrResultsUnavailable)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "run-6", string(item.GetUID()))
		})
	}
}

func TestTektonResultsRejectsForeignRecords(t *testing.T) {
	namespace, err := ns.DevOpsCI.Name("demo-shop")
	require.NoError(t, err)
	other, err := ns.DevOpsCI.Name("other-shop")
	require.NoError(t, err)
	record := func(parent, payloadNS, uid string) tektonResultsRecord {
		var rec tektonResultsRecord
		rec.Name = parent + "/results/" + uid + "/records/" + uid
		rec.Data.Type = "tekton.dev/v1.PipelineRun"
		rec.Data.Value = base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf(`{"metadata":{"namespace":%q,"uid":%q}}`, payloadNS, uid)))
		return rec
	}
	foreignPayload := record(namespace, other, "foreign")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/results.tekton.dev/v1alpha2/parents/" + namespace + "/results/foreign/records/foreign":
			_ = json.NewEncoder(w).Encode(foreignPayload)
		case "/apis/results.tekton.dev/v1alpha2/parents/" + namespace + "/results/-/records":
			_ = json.NewEncoder(w).Encode(tektonResultsListRecordsResponse{Records: []tektonResultsRecord{
				foreignPayload, record(other, namespace, "wrong-parent"), record(namespace, namespace, "local"),
			}})
		default:
			t.Errorf("unexpected parent: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := &TektonResultsClient{baseURL: srv.URL, data: &Data{log: slog.Default()}}
	list, degraded := client.ListPipelineRuns(t.Context(), namespace)
	require.False(t, degraded)
	require.Len(t, list, 1)
	require.Equal(t, "local", string(list[0].UID))
	_, err = client.GetPipelineRun(t.Context(), namespace, "foreign")
	require.ErrorIs(t, err, biz.ErrNotFound)
}
