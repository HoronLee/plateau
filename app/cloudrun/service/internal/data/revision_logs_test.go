package data

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	v1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent/enttest"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/infra/logging"
	namespace "github.com/HoronLee/plateau/internal/ns"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	pkgch "github.com/Servora-Kit/servora/infra/clickhouse"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

type logsTestCluster struct {
	mu          sync.Mutex
	serviceUID  string
	ksvcUID     types.UID
	revisionUID types.UID
	pods        []corev1.Pod
}

func newLogsTestFixture(t *testing.T, reader *logging.Reader) (*Data, v1.ServiceName, *logsTestCluster) {
	t.Helper()
	svcName := v1.NewServiceName("proj-logs", "local", "web")
	space, err := namespace.CloudRun.Name(svcName.Project)
	require.NoError(t, err)

	state := &logsTestCluster{
		serviceUID:  "catalog",
		ksvcUID:     "ksvc-v1",
		revisionUID: "v1",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		state.mu.Lock()
		defer state.mu.Unlock()

		p := r.URL.Path
		switch {
		case p == "/api/v1/namespaces/kube-system":
			_ = json.NewEncoder(w).Encode(&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: "kube-system", UID: "c"},
			})
		case p == "/api/v1/namespaces/"+space:
			_ = json.NewEncoder(w).Encode(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
				Name: space, UID: "space", Labels: map[string]string{k8s.LabelManagedBy: k8s.ManagedByPlateau, k8s.MetadataKeyProduct: namespace.CloudRun.Product},
				Annotations: map[string]string{k8s.MetadataKeyProjectID: svcName.Project, k8s.LabelLocation: svcName.Location},
			}})
		case p == "/api/v1/namespaces/"+space+"/pods":
			items := make([]corev1.Pod, len(state.pods))
			copy(items, state.pods)
			_ = json.NewEncoder(w).Encode(&corev1.PodList{Items: items})
		case p == "/apis/serving.knative.dev/v1/namespaces/"+space+"/services/"+svcName.Service:
			_ = json.NewEncoder(w).Encode(&servingv1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      svcName.Service,
					Namespace: space,
					UID:       state.ksvcUID,
					Labels: map[string]string{
						k8s.LabelManagedBy:   k8s.ManagedByPlateau,
						labelCloudRunService: svcName.Service,
					},
					Annotations: map[string]string{
						annotationServiceUID:     state.serviceUID,
						annotationRouteCode:      RouteCode(svcName.Project, svcName.Location),
						k8s.MetadataKeyProjectID: svcName.Project,
					},
				},
			})
		case strings.HasPrefix(p, "/apis/serving.knative.dev/v1/namespaces/"+space+"/revisions/"):
			revID := p[strings.LastIndex(p, "/")+1:]
			_ = json.NewEncoder(w).Encode(&servingv1.Revision{
				ObjectMeta: metav1.ObjectMeta{
					Name:      revID,
					Namespace: space,
					UID:       state.revisionUID,
					Labels: map[string]string{
						serving.ServiceLabelKey:    svcName.Service,
						serving.ServiceUIDLabelKey: string(state.ksvcUID),
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(&metav1.Status{
				Status: metav1.StatusFailure,
				Code:   http.StatusNotFound,
				Reason: metav1.StatusReasonNotFound,
			})
		}
	}))
	t.Cleanup(srv.Close)

	localSecret := &corev1.Secret{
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
`, srv.URL)),
		},
	}
	disabledFallback := false
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool, cleanupPool, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{LocalFallback: &disabledFallback},
		logger,
		k8s.WithManagementClient(k8sfake.NewClientset(localSecret)),
		k8s.WithClientOptions(k8s.WithRESTConfig(&rest.Config{Host: srv.URL})),
	)
	require.NoError(t, err)
	t.Cleanup(cleanupPool)

	entClient := enttest.Open(t, "sqlite3", "file:cloudrun_logs_"+rand.Text()+"?mode=memory&cache=shared&_fk=1")
	t.Cleanup(func() { _ = entClient.Close() })

	d, err := NewData(entClient, pool, nil, logger, reader)
	require.NoError(t, err)
	return d, svcName, state
}

func TestRevisionLogsLifecycle(t *testing.T) {
	addr := os.Getenv("LOGGING_TEST_CLICKHOUSE_ADDR")
	if addr == "" {
		t.Skip("set LOGGING_TEST_CLICKHOUSE_ADDR for the log lifecycle integration test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	cfg := &clickhousepb.ClickHouse{
		Addrs:    []string{addr},
		Database: "default",
		Username: cmp.Or(os.Getenv("CLICKHOUSE_USER"), "clickhouse"),
		Password: cmp.Or(os.Getenv("CLICKHOUSE_PASSWORD"), "clickhouse"),
	}
	admin, closeAdmin, err := pkgch.New(cfg)
	require.NoError(t, err)
	defer closeAdmin()

	database := "cloudrun_logs_" + rand.Text()
	db := clickhouse.Named("db", database)
	require.NoError(t, admin.Exec(ctx, `CREATE DATABASE {db:Identifier}`, db))
	defer func() { require.NoError(t, admin.Exec(t.Context(), `DROP DATABASE {db:Identifier} SYNC`, db)) }()

	cfg.Database = database
	conn, closeConn, err := pkgch.New(cfg)
	require.NoError(t, err)
	defer closeConn()

	require.NoError(t, conn.Exec(ctx, `CREATE TABLE otel_logs (
		Timestamp DateTime64(9), EventName String, Body String,
		ResourceAttributes Map(String, String), LogAttributes Map(String, String)
	) ENGINE = MergeTree ORDER BY Timestamp`))

	reader, err := logging.NewReader(conn, 7*24*time.Hour, 10*time.Millisecond)
	require.NoError(t, err)

	d, svcName, cluster := newLogsTestFixture(t, reader)
	services, err := NewServiceRepo(d)
	require.NoError(t, err)
	_, err = services.CreateCatalog(ctx, svcName, &v1.Service{Uid: "catalog", Etag: "v1"})
	require.NoError(t, err)

	uc, err := biz.NewRevisionUsecase(services, &revisionRepo{data: d})
	require.NoError(t, err)
	name := v1.NewRevisionName(svcName.Project, svcName.Location, svcName.Service, "web-00001")
	ns, err := namespace.CloudRun.Name(svcName.Project)
	require.NoError(t, err)

	require.NoError(t, conn.Exec(ctx, `INSERT INTO otel_logs SELECT now64(9) - toIntervalSecond(10 - number), '',
		['first','second','initial','expired previous','replacement'][number+1],
		map(
			'k8s.cluster.uid','c',
			'plateau.workload.uid',['v1','v1','v1','v1','v2'][number+1],
			'k8s.pod.uid',['a','a','b','d','new'][number+1],
			'k8s.pod.name',['instance-a','instance-a','instance-b','instance-d','instance-new'][number+1],
			'k8s.container.name','user-container',
			'k8s.container.restart_count',['0','1','0','0','0'][number+1]
		),
		map('log.iostream','stdout','log.record.uid',toString(number)) FROM numbers(5)`))

	list := func(q biz.LogListQuery) biz.LogPage {
		t.Helper()
		page, err := uc.ListRevisionLogs(ctx, name, q)
		require.NoError(t, err)
		return page
	}

	// 1. Scale-to-zero (0 live Pods): historical logs remain readable by immutable Revision UID without PG instance tables.
	zeroPodPage := list(biz.LogListQuery{})
	require.Len(t, zeroPodPage.Entries, 4)
	require.False(t, zeroPodPage.HasPrevious)

	// 2. Live restarted Pods enable HasPrevious only when ClickHouse holds matching records for (RestartCount - 1).
	makePod := func(uid types.UID, restarts int32) corev1.Pod {
		return corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "instance-" + string(uid),
				Namespace: ns,
				UID:       uid,
				Labels: map[string]string{
					serving.ServiceLabelKey:    svcName.Service,
					serving.ServiceUIDLabelKey: "ksvc-v1",
					serving.RevisionLabelKey:   name.Revision,
					serving.RevisionUID:        "v1",
				},
			},
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:         biz.UserContainerName,
					RestartCount: restarts,
				}},
			},
		}
	}
	cluster.mu.Lock()
	cluster.pods = []corev1.Pod{
		makePod("a", 2),
		makePod("b", 1),
		makePod("d", 2), // run 1 of pod d has no ClickHouse rows
	}
	cluster.mu.Unlock()

	require.False(t, list(biz.LogListQuery{PodUID: "d"}).HasPrevious)
	require.False(t, list(biz.LogListQuery{PodUID: "a", Keyword: "first"}).HasPrevious)
	page := list(biz.LogListQuery{PageSize: 1})
	require.NotEmpty(t, page.NextPageToken)
	require.True(t, page.HasPrevious)

	var messages []string
	allow := func() error { return nil }
	err = uc.WatchRevisionLogs(ctx, name, biz.LogWatchQuery{Previous: true, Follow: false}, allow, func(entry *v1.LogEntry) error {
		messages = append(messages, entry.Message)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{"second", "initial"}, messages)

	err = uc.WatchRevisionLogs(ctx, name, biz.LogWatchQuery{PodUID: "missing", Previous: true, Follow: false}, allow, func(*v1.LogEntry) error {
		return nil
	})
	require.ErrorIs(t, err, biz.ErrInvalidSpec)

	// 3. Deleting the service catalog causes the next periodic watch check to terminate with ErrNotFound.
	messages = nil
	deleted := false
	err = uc.WatchRevisionLogs(ctx, name, biz.LogWatchQuery{Follow: true}, allow, func(entry *v1.LogEntry) error {
		messages = append(messages, entry.Message)
		if !deleted {
			deleted = true
			require.NoError(t, services.DeleteCatalog(ctx, "catalog"))
		}
		return nil
	})
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.Equal(t, []string{"first", "second", "initial", "expired previous"}, messages)

	_, err = uc.ListRevisionLogs(ctx, name, biz.LogListQuery{})
	require.ErrorIs(t, err, biz.ErrNotFound)

	// 4. Recreating a same-name service gets a fresh catalog UID & Revision UID; old tokens and late v1 logs never leak.
	_, err = services.CreateCatalog(ctx, svcName, &v1.Service{Uid: "replacement", Etag: "v2"})
	require.NoError(t, err)
	cluster.mu.Lock()
	cluster.serviceUID = "replacement"
	cluster.ksvcUID = "ksvc-v2"
	cluster.revisionUID = "v2"
	cluster.pods = nil
	cluster.mu.Unlock()

	_, err = uc.ListRevisionLogs(ctx, name, biz.LogListQuery{PageToken: page.NextPageToken})
	require.ErrorIs(t, err, biz.ErrInvalidSpec)

	require.NoError(t, conn.Exec(ctx, `INSERT INTO otel_logs SELECT now64(9), '', 'late', ResourceAttributes,
		map('log.iostream','stdout','log.record.uid','late') FROM otel_logs WHERE Body='first'`))

	recreated := list(biz.LogListQuery{})
	require.Len(t, recreated.Entries, 1)
	require.Equal(t, "replacement", recreated.Entries[0].Message)
}
