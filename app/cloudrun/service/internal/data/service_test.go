package data_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent/enttest"
	"github.com/HoronLee/plateau/infra/k8s"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"knative.dev/networking/pkg/apis/networking"
	"knative.dev/pkg/apis"
	duckv1 "knative.dev/pkg/apis/duck/v1"
	"knative.dev/serving/pkg/apis/autoscaling"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
	servingclient "knative.dev/serving/pkg/client/clientset/versioned/typed/serving/v1"
)

// fakeRegionalCluster simulates a Kubernetes + Knative Serving API server over HTTP,
// exercising real client-go and knative.dev/serving REST serialization and chunked log streaming.
type fakeRegionalCluster struct {
	mu               sync.Mutex
	srv              *httptest.Server
	unavailable      atomic.Bool
	quotaReject      atomic.Bool
	conflictOnUpdate atomic.Bool
	conflictOnBind   atomic.Bool
	rejectRegistry   atomic.Bool
	loseSecretReply  atomic.Bool
	loseServiceReply atomic.Bool
	namespaces       map[string]*corev1.Namespace
	secrets          map[string]map[string]*corev1.Secret
	secretRequests   []string
	pods             map[string][]*corev1.Pod
	events           map[string][]*corev1.Event
	services         map[string]map[string]*servingv1.Service
	revisions        map[string]map[string]*servingv1.Revision
	podLogs          map[string][]string
	holdFollow       atomic.Bool
	activeLogStreams atomic.Int32
	lastLogQueries   []string
	resourceSeq      int64
}

func newFakeRegionalCluster(t *testing.T) *fakeRegionalCluster {
	t.Helper()
	c := &fakeRegionalCluster{
		namespaces: make(map[string]*corev1.Namespace),
		secrets:    make(map[string]map[string]*corev1.Secret),
		pods:       make(map[string][]*corev1.Pod),
		events:     make(map[string][]*corev1.Event),
		services:   make(map[string]map[string]*servingv1.Service),
		revisions:  make(map[string]map[string]*servingv1.Revision),
		podLogs:    make(map[string][]string),
	}
	c.srv = httptest.NewServer(http.HandlerFunc(c.serveHTTP))
	t.Cleanup(func() {
		c.srv.Close()
		require.NotContains(t, c.secretRequests, "LIST")
	})
	return c
}

func (c *fakeRegionalCluster) nextResourceVersionLocked() string {
	c.resourceSeq++
	return strconv.FormatInt(c.resourceSeq, 10)
}

func decodeK8sBody(r *http.Request, dst runtime.Object) error {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if strings.Contains(r.Header.Get("Content-Type"), "protobuf") {
		_, _, decErr := scheme.Codecs.UniversalDeserializer().Decode(raw, nil, dst)
		return decErr
	}
	return json.Unmarshal(raw, dst)
}

func writeK8sStatus(w http.ResponseWriter, code int, reason metav1.StatusReason, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(&metav1.Status{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
		Status:   metav1.StatusFailure,
		Code:     int32(code),
		Reason:   reason,
		Message:  msg,
	})
}

func writeK8sJSON(w http.ResponseWriter, code int, obj any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(obj)
}

func checkDeletePreconditions(w http.ResponseWriter, req *http.Request, meta metav1.ObjectMeta) bool {
	var options metav1.DeleteOptions
	if err := decodeK8sBody(req, &options); err != nil {
		writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
		return false
	}
	if pre := options.Preconditions; pre != nil && (ptr.Deref(pre.UID, meta.UID) != meta.UID || ptr.Deref(pre.ResourceVersion, meta.ResourceVersion) != meta.ResourceVersion) {
		writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonConflict, "delete precondition failed")
		return false
	}
	return true
}

func (c *fakeRegionalCluster) collectSecretsLocked(ns string, owner types.UID) {
	for name, secret := range c.secrets[ns] {
		remaining := slices.DeleteFunc(secret.OwnerReferences, func(ref metav1.OwnerReference) bool { return ref.UID == owner })
		if len(remaining) == len(secret.OwnerReferences) {
			continue
		}
		if len(remaining) == 0 {
			delete(c.secrets[ns], name)
			continue
		}
		secret.OwnerReferences = remaining
		secret.ResourceVersion = c.nextResourceVersionLocked()
	}
}

func (c *fakeRegionalCluster) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if c.unavailable.Load() {
		writeK8sStatus(w, http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, "apiserver unreachable")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	parts := strings.Split(path, "/")

	// CoreV1: api/v1/...
	if len(parts) >= 3 && parts[0] == "api" && parts[1] == "v1" {
		c.handleCoreV1(w, r, parts[2:])
		return
	}
	// Knative Serving: apis/serving.knative.dev/v1/namespaces/{ns}/{resource}[/{name}]
	if len(parts) >= 6 && parts[0] == "apis" && parts[1] == "serving.knative.dev" && parts[2] == "v1" && parts[3] == "namespaces" {
		c.handleServingV1(w, r, parts[4], parts[5], parts[6:])
		return
	}
	writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "unknown endpoint "+r.URL.Path)
}

func (c *fakeRegionalCluster) handleCoreV1(w http.ResponseWriter, r *http.Request, restParts []string) {
	// api/v1/namespaces[/{ns}]
	if restParts[0] == "namespaces" && len(restParts) <= 2 {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && len(restParts) == 2:
			ns, ok := c.namespaces[restParts[1]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "namespace not found")
				return
			}
			writeK8sJSON(w, http.StatusOK, ns)
		case r.Method == http.MethodPost && len(restParts) == 1:
			var ns corev1.Namespace
			if err := decodeK8sBody(r, &ns); err != nil {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
				return
			}
			if _, exists := c.namespaces[ns.Name]; exists {
				writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonAlreadyExists, "namespace exists")
				return
			}
			ns.ResourceVersion = c.nextResourceVersionLocked()
			c.namespaces[ns.Name] = &ns
			writeK8sJSON(w, http.StatusCreated, &ns)
		case r.Method == http.MethodPut && len(restParts) == 2:
			var ns corev1.Namespace
			if err := decodeK8sBody(r, &ns); err != nil {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
				return
			}
			ns.ResourceVersion = c.nextResourceVersionLocked()
			c.namespaces[ns.Name] = &ns
			writeK8sJSON(w, http.StatusOK, &ns)
		default:
			writeK8sStatus(w, http.StatusMethodNotAllowed, metav1.StatusReasonMethodNotAllowed, r.Method)
		}
		return
	}

	if len(restParts) < 3 || restParts[0] != "namespaces" {
		writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "not found")
		return
	}
	ns := restParts[1]
	resourceKind := restParts[2]
	tail := restParts[3:]

	switch resourceKind {
	case "secrets":
		c.mu.Lock()
		defer c.mu.Unlock()
		if r.Method == http.MethodGet && len(tail) == 0 {
			c.secretRequests = append(c.secretRequests, "LIST")
			writeK8sStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, "cannot list secrets")
			return
		}
		c.secretRequests = append(c.secretRequests, r.Method)
		if c.secrets[ns] == nil {
			c.secrets[ns] = make(map[string]*corev1.Secret)
		}
		switch {
		case r.Method == http.MethodGet && len(tail) == 1:
			sec, ok := c.secrets[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "secret not found")
				return
			}
			writeK8sJSON(w, http.StatusOK, sec)
		case r.Method == http.MethodPost && len(tail) == 0:
			var sec corev1.Secret
			if err := decodeK8sBody(r, &sec); err != nil {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
				return
			}
			if _, exists := c.secrets[ns][sec.Name]; exists {
				writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonAlreadyExists, "secret exists")
				return
			}
			if sec.Type == corev1.SecretTypeDockerConfigJson && c.rejectRegistry.Swap(false) {
				writeK8sStatus(w, http.StatusUnprocessableEntity, metav1.StatusReasonInvalid, "invalid registry data: "+string(sec.Data[corev1.DockerConfigJsonKey]))
				return
			}
			sec.Namespace = ns
			sec.UID = types.UID(uuid.NewString())
			sec.ResourceVersion = c.nextResourceVersionLocked()
			c.secrets[ns][sec.Name] = &sec
			if c.loseSecretReply.Swap(false) {
				writeK8sStatus(w, http.StatusGatewayTimeout, metav1.StatusReasonTimeout, "lost secret response")
				return
			}
			writeK8sJSON(w, http.StatusCreated, &sec)
		case r.Method == http.MethodPut && len(tail) == 1:
			existing, ok := c.secrets[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "secret not found")
				return
			}
			var sec corev1.Secret
			if err := decodeK8sBody(r, &sec); err != nil {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
				return
			}
			if c.conflictOnBind.Swap(false) {
				existing.ResourceVersion = c.nextResourceVersionLocked()
				existing.Annotations["test.example/updated"] = "true"
			}
			if sec.Name != existing.Name || sec.UID != existing.UID || sec.ResourceVersion != existing.ResourceVersion {
				writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonConflict, "secret has been modified")
				return
			}
			if sec.Type != existing.Type || ptr.Deref(existing.Immutable, false) &&
				(!ptr.Deref(sec.Immutable, false) || !equality.Semantic.DeepEqual(sec.Data, existing.Data) || len(sec.StringData) > 0) {
				writeK8sStatus(w, http.StatusUnprocessableEntity, metav1.StatusReasonInvalid, "immutable secret")
				return
			}
			sec.Namespace = ns
			sec.ResourceVersion = c.nextResourceVersionLocked()
			c.secrets[ns][tail[0]] = &sec
			writeK8sJSON(w, http.StatusOK, &sec)
		case r.Method == http.MethodDelete && len(tail) == 1:
			sec, ok := c.secrets[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "secret not found")
				return
			}
			if !checkDeletePreconditions(w, r, sec.ObjectMeta) {
				return
			}
			delete(c.secrets[ns], tail[0])
			writeK8sJSON(w, http.StatusOK, &metav1.Status{Status: metav1.StatusSuccess})
		default:
			writeK8sStatus(w, http.StatusMethodNotAllowed, metav1.StatusReasonMethodNotAllowed, r.Method)
		}

	case "pods":
		if r.Method == http.MethodGet && len(tail) == 0 {
			c.mu.Lock()
			items := make([]corev1.Pod, 0, len(c.pods[ns]))
			for _, p := range c.pods[ns] {
				items = append(items, *p.DeepCopy())
			}
			c.mu.Unlock()
			writeK8sJSON(w, http.StatusOK, &corev1.PodList{Items: items})
			return
		}
		if r.Method == http.MethodGet && len(tail) == 2 && tail[1] == "log" {
			podName := tail[0]
			c.mu.Lock()
			c.lastLogQueries = append(c.lastLogQueries, r.URL.RawQuery)
			lines := append([]string(nil), c.podLogs[podName]...)
			c.mu.Unlock()

			if r.URL.Query().Get("container") != biz.UserContainerName {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, "expected user-container")
				return
			}

			c.activeLogStreams.Add(1)
			defer c.activeLogStreams.Add(-1)

			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			for _, ln := range lines {
				_, _ = fmt.Fprintln(w, ln)
				if flusher != nil {
					flusher.Flush()
				}
			}
			if c.holdFollow.Load() && r.URL.Query().Get("follow") == "true" {
				<-r.Context().Done()
			}
			return
		}

	case "events":
		c.mu.Lock()
		items := make([]corev1.Event, 0, len(c.events[ns]))
		for _, ev := range c.events[ns] {
			items = append(items, *ev.DeepCopy())
		}
		c.mu.Unlock()
		writeK8sJSON(w, http.StatusOK, &corev1.EventList{Items: items})
	}
}

func (c *fakeRegionalCluster) handleServingV1(w http.ResponseWriter, r *http.Request, ns, res string, tail []string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch res {
	case "services":
		if c.services[ns] == nil {
			c.services[ns] = make(map[string]*servingv1.Service)
		}
		switch {
		case r.Method == http.MethodPost && len(tail) == 0:
			if c.quotaReject.Load() {
				writeK8sStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, "pods is forbidden: exceeded quota: tenant-quota")
				return
			}
			var svc servingv1.Service
			if err := json.NewDecoder(r.Body).Decode(&svc); err != nil {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
				return
			}
			if _, exists := c.services[ns][svc.Name]; exists {
				writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonAlreadyExists, "service exists")
				return
			}
			svc.UID = types.UID(uuid.NewString())
			c.stampKnativeServiceStatusLocked(ns, &svc)
			c.services[ns][svc.Name] = &svc
			if c.loseServiceReply.Swap(false) {
				writeK8sStatus(w, http.StatusGatewayTimeout, metav1.StatusReasonTimeout, "lost service response")
				return
			}
			writeK8sJSON(w, http.StatusCreated, &svc)

		case r.Method == http.MethodGet && len(tail) == 1:
			svc, ok := c.services[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "service not found")
				return
			}
			writeK8sJSON(w, http.StatusOK, svc)

		case r.Method == http.MethodGet && len(tail) == 0:
			items := make([]servingv1.Service, 0, len(c.services[ns]))
			for _, svc := range c.services[ns] {
				items = append(items, *svc.DeepCopy())
			}
			writeK8sJSON(w, http.StatusOK, &servingv1.ServiceList{Items: items})

		case r.Method == http.MethodPut && len(tail) == 1:
			existing, ok := c.services[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "service not found")
				return
			}
			var svc servingv1.Service
			if err := json.NewDecoder(r.Body).Decode(&svc); err != nil {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
				return
			}
			if c.conflictOnUpdate.Swap(false) {
				existing.ResourceVersion = c.nextResourceVersionLocked()
			}
			if svc.Name != existing.Name || svc.UID != existing.UID || svc.ResourceVersion != existing.ResourceVersion {
				writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonConflict, "object has been modified")
				return
			}
			c.stampKnativeServiceStatusLocked(ns, &svc)
			c.services[ns][tail[0]] = &svc
			writeK8sJSON(w, http.StatusOK, &svc)

		case r.Method == http.MethodDelete && len(tail) == 1:
			svc, ok := c.services[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "service not found")
				return
			}
			if !checkDeletePreconditions(w, r, svc.ObjectMeta) {
				return
			}
			delete(c.services[ns], tail[0])
			c.collectSecretsLocked(ns, svc.UID)
			for name, rev := range c.revisions[ns] {
				if rev.Labels[serving.ServiceUIDLabelKey] == string(svc.UID) {
					delete(c.revisions[ns], name)
					c.collectSecretsLocked(ns, rev.UID)
				}
			}
			writeK8sJSON(w, http.StatusOK, &metav1.Status{Status: metav1.StatusSuccess})
		}

	case "revisions":
		if c.revisions[ns] == nil {
			c.revisions[ns] = make(map[string]*servingv1.Revision)
		}
		switch {
		case r.Method == http.MethodGet && len(tail) == 1:
			rev, ok := c.revisions[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "revision not found")
				return
			}
			writeK8sJSON(w, http.StatusOK, rev)

		case r.Method == http.MethodGet && len(tail) == 0:
			selector, err := labels.Parse(r.URL.Query().Get("labelSelector"))
			if err != nil {
				writeK8sStatus(w, http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
				return
			}
			items := make([]servingv1.Revision, 0, len(c.revisions[ns]))
			for _, rev := range c.revisions[ns] {
				if selector.Matches(labels.Set(rev.Labels)) {
					items = append(items, *rev.DeepCopy())
				}
			}
			writeK8sJSON(w, http.StatusOK, &servingv1.RevisionList{Items: items})
		case r.Method == http.MethodDelete && len(tail) == 1:
			rev, ok := c.revisions[ns][tail[0]]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "revision not found")
				return
			}
			if !checkDeletePreconditions(w, r, rev.ObjectMeta) {
				return
			}
			delete(c.revisions[ns], rev.Name)
			c.collectSecretsLocked(ns, rev.UID)
			writeK8sJSON(w, http.StatusOK, &metav1.Status{Status: metav1.StatusSuccess})
		}
	}
}

func (c *fakeRegionalCluster) stampKnativeServiceStatusLocked(ns string, svc *servingv1.Service) {
	svc.Namespace = ns
	previous := c.services[ns][svc.Name]
	gen := int64(1)
	if previous != nil {
		gen = previous.Generation
		if !equality.Semantic.DeepEqual(svc.Spec, previous.Spec) {
			gen++
		}
	}
	svc.Generation = gen
	svc.ResourceVersion = c.nextResourceVersionLocked()
	newRevision := previous == nil || !equality.Semantic.DeepEqual(svc.Spec.Template, previous.Spec.Template)
	revName := fmt.Sprintf("%s-%05d", svc.Name, gen)
	if !newRevision {
		revName = previous.Status.LatestCreatedRevisionName
	}
	svcURL, _ := apis.ParseURL(fmt.Sprintf("https://%s-%s.run.plateau.localhost", svc.Name, ns))
	now := apis.VolatileTime{Inner: metav1.NewTime(time.Now().UTC())}
	svc.Status = servingv1.ServiceStatus{
		Status: duckv1.Status{
			ObservedGeneration: gen,
			Conditions: duckv1.Conditions{
				{
					Type:               servingv1.ServiceConditionReady,
					Status:             corev1.ConditionTrue,
					Reason:             "Ready",
					LastTransitionTime: now,
				},
			},
		},
		ConfigurationStatusFields: servingv1.ConfigurationStatusFields{
			LatestCreatedRevisionName: revName,
			LatestReadyRevisionName:   revName,
		},
		RouteStatusFields: servingv1.RouteStatusFields{
			URL: svcURL,
		},
	}
	for _, t := range svc.Spec.Traffic {
		observed := t
		if observed.RevisionName == "" {
			observed.RevisionName = revName
		}
		if observed.Tag != "" {
			tagURL, _ := apis.ParseURL(fmt.Sprintf("https://%s---%s-%s.run.plateau.localhost", observed.Tag, svc.Name, ns))
			observed.URL = tagURL
		}
		svc.Status.Traffic = append(svc.Status.Traffic, observed)
	}

	if !newRevision {
		return
	}
	if c.revisions[ns] == nil {
		c.revisions[ns] = make(map[string]*servingv1.Revision)
	}
	template := svc.Spec.Template.DeepCopy()
	template.Labels[serving.ServiceLabelKey] = svc.Name
	template.Labels[serving.ServiceUIDLabelKey] = string(svc.UID)
	template.Labels[serving.ConfigurationGenerationLabelKey] = strconv.FormatInt(gen, 10)
	desired := int32(1)
	actual := int32(1)
	c.revisions[ns][revName] = &servingv1.Revision{
		ObjectMeta: metav1.ObjectMeta{
			Name:              revName,
			Namespace:         ns,
			UID:               types.UID(uuid.NewString()),
			ResourceVersion:   c.nextResourceVersionLocked(),
			Generation:        1,
			CreationTimestamp: metav1.NewTime(time.Now().UTC().Add(time.Duration(gen) * time.Second)),
			Labels:            template.Labels,
			Annotations:       template.Annotations,
		},
		Spec: template.Spec,
		Status: servingv1.RevisionStatus{
			Status: duckv1.Status{
				ObservedGeneration: 1,
				Conditions: duckv1.Conditions{
					{Type: servingv1.RevisionConditionReady, Status: corev1.ConditionTrue},
					{Type: servingv1.RevisionConditionActive, Status: corev1.ConditionTrue},
				},
			},
			ContainerStatuses: []servingv1.ContainerStatus{
				{Name: biz.UserContainerName, ImageDigest: "ghcr.io/acme/app@sha256:abcdef0123456789"},
			},
			DesiredReplicas: &desired,
			ActualReplicas:  &actual,
		},
	}
}

func testClusterKubeconfig(serverURL string) []byte {
	return []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
  - name: remote
    cluster:
      server: %s
contexts:
  - name: remote
    context:
      cluster: remote
      user: bot
current-context: remote
users:
  - name: bot
    user:
      token: test-token
`, serverURL))
}

func setupDataTestEnv(t *testing.T) (*biz.ServiceUsecase, *biz.RevisionUsecase, *fakeRegionalCluster, *fakeRegionalCluster) {
	t.Helper()
	ctx := t.Context()

	dbName := "cloudrun_data_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	entClient := enttest.Open(t, "sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared&_fk=1", dbName))
	t.Cleanup(func() { _ = entClient.Close() })

	localCluster := newFakeRegionalCluster(t)
	remoteCluster := newFakeRegionalCluster(t)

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
			k8s.SecretDataKubeconfig: testClusterKubeconfig(localCluster.srv.URL),
		},
	}
	remoteSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-asia",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "asia-east1",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: testClusterKubeconfig(remoteCluster.srv.URL),
		},
	}

	disabledFallback := false
	mgmt := k8sfake.NewClientset(localSecret, remoteSecret)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool, cleanup, err := k8s.NewPool(
		ctx,
		&k8spb.Cluster{LocalFallback: &disabledFallback},
		logger,
		k8s.WithManagementClient(mgmt),
		k8s.WithClientOptions(k8s.WithRESTConfig(&rest.Config{Host: localCluster.srv.URL})),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	d, err := data.NewData(entClient, pool, nil, logger)
	require.NoError(t, err)
	svcRepo, err := data.NewServiceRepo(d)
	require.NoError(t, err)
	revRepo, err := data.NewRevisionRepo(d)
	require.NoError(t, err)

	svcUC, err := biz.NewServiceUsecase(svcRepo, nil)
	require.NoError(t, err)
	revUC, err := biz.NewRevisionUsecase(svcRepo, revRepo)
	require.NoError(t, err)
	return svcUC, revUC, localCluster, remoteCluster
}

func TestDataKnativeTranslationManagedSecretsAndCascadeDelete(t *testing.T) {
	t.Parallel()

	svcUC, revUC, localCluster, _ := setupDataTestEnv(t)
	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	ctx := t.Context()

	projID := "019ae38f-1111-7abc-89de-0123456789ab"
	ns, err := k8s.WorkloadNamespaceName(projID)
	require.NoError(t, err)
	require.Len(t, ns, 20)

	svcName := cloudrunv1.NewServiceName(projID, "local", "pay-worker")
	ingressInternal := cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_INTERNAL_ONLY
	protoH2C := cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_H2C

	createInput := &cloudrunv1.Service{
		DisplayName: proto.String("Payment Worker"),
		Description: proto.String("gRPC internal payment service"),
		Ingress:     &ingressInternal,
		RegistryAuth: &cloudrunv1.RegistryAuth{
			Server:   proto.String("ghcr.io"),
			Username: proto.String("bot"),
			Password: proto.String("super-secret-pull-token"),
		},
		Template: &cloudrunv1.RevisionTemplate{
			MinInstanceCount:              proto.Int32(1),
			MaxInstanceCount:              proto.Int32(8),
			MaxInstanceRequestConcurrency: proto.Int32(50),
			TimeoutSeconds:                proto.Int32(120),
			Container: &cloudrunv1.Container{
				Image:         proto.String("ghcr.io/acme/pay-worker:v1"),
				Command:       []string{"/app/pay"},
				Args:          []string{"--serve"},
				Cpu:           proto.String("500m"),
				Memory:        proto.String("256Mi"),
				ContainerPort: proto.Int32(9090),
				Protocol:      &protoH2C,
				Env: []*cloudrunv1.EnvVar{
					{Name: "LOG_FORMAT", ValueSource: &cloudrunv1.EnvVar_Value{Value: "json"}},
					{Name: "STRIPE_KEY", ValueSource: &cloudrunv1.EnvVar_SecretValue{SecretValue: "sk_live_top_secret"}},
				},
				StartupProbe: &cloudrunv1.Probe{
					PeriodSeconds: proto.Int32(5),
					ProbeType: &cloudrunv1.Probe_TcpSocket{
						TcpSocket: &cloudrunv1.TCPSocketAction{Port: proto.Int32(9090)},
					},
				},
				LivenessProbe: &cloudrunv1.Probe{
					InitialDelaySeconds: proto.Int32(10),
					ProbeType: &cloudrunv1.Probe_HttpGet{
						HttpGet: &cloudrunv1.HTTPGetAction{Path: proto.String("/healthz")},
					},
				},
			},
		},
	}

	preparedCreate, err := plan.PrepareCreate(createInput)
	require.NoError(t, err)

	localCluster.quotaReject.Store(true)
	_, err = svcUC.CreateService(ctx, svcName, preparedCreate)
	require.ErrorIs(t, err, biz.ErrQuotaExceeded)
	localCluster.quotaReject.Store(false)
	localCluster.mu.Lock()
	remaining := len(localCluster.secrets[ns])
	requests := slices.Clone(localCluster.secretRequests)
	localCluster.mu.Unlock()
	require.Zero(t, remaining)
	require.ElementsMatch(t, []string{http.MethodPost, http.MethodPost, http.MethodDelete, http.MethodDelete}, requests)

	created, err := svcUC.CreateService(ctx, svcName, preparedCreate)
	require.NoError(t, err)
	resp, err := plan.ToResponse(created)
	require.NoError(t, err)

	// Verify zero plaintext leakage in response.
	require.Nil(t, resp.GetRegistryAuth())
	require.True(t, resp.GetHasRegistryAuth())
	require.Len(t, resp.GetTemplate().GetContainer().GetEnv(), 2)
	for _, ev := range resp.GetTemplate().GetContainer().GetEnv() {
		if ev.GetName() == "STRIPE_KEY" {
			require.True(t, ev.GetHasSecret())
			require.Empty(t, ev.GetSecretValue())
			require.Empty(t, ev.GetValue())
		}
	}

	// Verify Knative Service & K8s Secrets inside pcp-xxxx Namespace.
	localCluster.mu.Lock()
	knSvc := localCluster.services[ns][svcName.Service]
	localCluster.mu.Unlock()

	require.NotNil(t, knSvc)
	require.NotNil(t, knSvc.Spec.Template.Spec.AutomountServiceAccountToken)
	require.False(t, *knSvc.Spec.Template.Spec.AutomountServiceAccountToken)
	require.Equal(t, serving.VisibilityClusterLocal, knSvc.Labels[networking.VisibilityLabelKey])
	require.Equal(t, autoscaling.KPA, knSvc.Spec.Template.Annotations[autoscaling.ClassAnnotationKey])
	require.Equal(t, "1", knSvc.Spec.Template.Annotations[autoscaling.MinScaleAnnotationKey])
	require.Equal(t, "8", knSvc.Spec.Template.Annotations[autoscaling.MaxScaleAnnotationKey])
	require.Equal(t, biz.UserContainerName, knSvc.Spec.Template.Spec.Containers[0].Name)
	require.Equal(t, "h2c", knSvc.Spec.Template.Spec.Containers[0].Ports[0].Name)
	template := knSvc.Spec.Template.Spec
	require.Len(t, template.Containers[0].Env, 2)
	envName := requireEnvSnapshotRef(t, template, "STRIPE_KEY")
	require.Len(t, template.ImagePullSecrets, 1)
	localCluster.mu.Lock()
	envSec := localCluster.secrets[ns][envName]
	regSec := localCluster.secrets[ns][template.ImagePullSecrets[0].Name]
	firstRevision := localCluster.revisions[ns][knSvc.Status.LatestCreatedRevisionName]
	localCluster.mu.Unlock()
	for _, snapshot := range []*corev1.Secret{envSec, regSec} {
		requireSnapshotOwners(t, snapshot, knSvc)
		require.Equal(t, created.GetUid(), snapshot.Annotations["plateau.dev/service-uid"])
	}
	require.NotEqual(t, envSec.Name, regSec.Name)
	require.Equal(t, corev1.SecretTypeOpaque, envSec.Type)
	require.Equal(t, "sk_live_top_secret", string(envSec.Data["STRIPE_KEY"]))
	require.Equal(t, corev1.SecretTypeDockerConfigJson, regSec.Type)
	require.Contains(t, string(regSec.Data[corev1.DockerConfigJsonKey]), "ghcr.io")

	// Retaining a non-existent secret key returns 400 ErrInvalidSpec.
	badRetainPatch, err := plan.PrepareUpdate(&cloudrunv1.Service{
		Name: svcName.MustFormat(),
		Etag: resp.GetEtag(),
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{
				Env: []*cloudrunv1.EnvVar{
					{Name: "UNKNOWN_SECRET", ValueSource: &cloudrunv1.EnvVar_RetainSecret{RetainSecret: true}},
				},
			},
		},
	}, &fieldmaskpb.FieldMask{Paths: []string{cloudrunv1.ServiceUpdateFields.TemplateContainerEnv.String()}})
	require.NoError(t, err)
	_, err = svcUC.UpdateService(ctx, svcName, badRetainPatch)
	require.ErrorIs(t, err, biz.ErrInvalidSpec)

	// Retain STRIPE_KEY, switch ingress to ALL, and clear registry_auth via update_mask.
	ingressAll := cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_ALL
	updPatch, err := plan.PrepareUpdate(&cloudrunv1.Service{
		Name:    svcName.MustFormat(),
		Etag:    resp.GetEtag(),
		Ingress: &ingressAll,
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{
				Env: []*cloudrunv1.EnvVar{
					{Name: "STRIPE_KEY", ValueSource: &cloudrunv1.EnvVar_RetainSecret{RetainSecret: true}},
					{Name: "NEW_SECRET", ValueSource: &cloudrunv1.EnvVar_SecretValue{SecretValue: "rotated-val"}},
				},
			},
		},
	}, &fieldmaskpb.FieldMask{Paths: []string{
		cloudrunv1.ServiceUpdateFields.Ingress.String(),
		cloudrunv1.ServiceUpdateFields.RegistryAuth.String(),
		cloudrunv1.ServiceUpdateFields.TemplateContainerEnv.String(),
	}})
	require.NoError(t, err)

	localCluster.conflictOnUpdate.Store(true)
	_, err = svcUC.UpdateService(ctx, svcName, updPatch)
	require.ErrorIs(t, err, biz.ErrConflict)
	localCluster.mu.Lock()
	remaining = len(localCluster.secrets[ns])
	currentEnv := localCluster.secrets[ns][envSec.Name]
	currentRegistry := localCluster.secrets[ns][regSec.Name]
	localCluster.mu.Unlock()
	require.Equal(t, 2, remaining)
	requireSnapshotOwners(t, currentEnv, knSvc)
	requireSnapshotOwners(t, currentRegistry, knSvc)
	require.Equal(t, envSec.UID, currentEnv.UID)
	require.Equal(t, regSec.UID, currentRegistry.UID)

	updated, err := svcUC.UpdateService(ctx, svcName, updPatch)
	require.NoError(t, err)
	require.False(t, updated.GetHasRegistryAuth())
	require.Equal(t, cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_ALL, updated.GetIngress())

	localCluster.mu.Lock()
	updatedService := localCluster.services[ns][svcName.Service]
	oldEnv := localCluster.secrets[ns][envSec.Name]
	oldRegistry := localCluster.secrets[ns][regSec.Name]
	localCluster.mu.Unlock()

	require.NotContains(t, updatedService.Labels, networking.VisibilityLabelKey)
	require.Empty(t, updatedService.Spec.Template.Spec.ImagePullSecrets)
	requireSnapshotOwners(t, oldEnv, firstRevision)
	requireSnapshotOwners(t, oldRegistry, firstRevision)
	require.NotContains(t, oldEnv.Data, "NEW_SECRET")
	require.Equal(t, regSec.Data, oldRegistry.Data)
	updatedSpec := updatedService.Spec.Template.Spec
	newName := requireEnvSnapshotRef(t, updatedSpec, "STRIPE_KEY")
	require.NotEqual(t, envSec.Name, newName)
	require.Equal(t, newName, requireEnvSnapshotRef(t, updatedSpec, "NEW_SECRET"))
	localCluster.mu.Lock()
	newEnv := localCluster.secrets[ns][newName]
	localCluster.mu.Unlock()
	requireSnapshotOwners(t, newEnv, updatedService)
	require.Equal(t, "sk_live_top_secret", string(newEnv.Data["STRIPE_KEY"]))
	require.Equal(t, "rotated-val", string(newEnv.Data["NEW_SECRET"]))

	// Revision read projection also masks secrets and preserves digest.
	revs, nextTok, err := revUC.ListRevisions(ctx, svcName, 1, "")
	require.NoError(t, err)
	require.Len(t, revs, 1)
	require.NotEmpty(t, nextTok)
	require.Equal(t, "ghcr.io/acme/app@sha256:abcdef0123456789", revs[0].GetImageDigest())
	for _, ev := range revs[0].GetContainer().GetEnv() {
		require.Empty(t, ev.GetSecretValue())
		if ev.GetHasSecret() {
			require.Empty(t, ev.GetValue())
		}
	}

	// Reusing revision page_token under a different service scope fails with 400.
	_, _, err = revUC.ListRevisions(ctx, cloudrunv1.NewServiceName(projID, "local", "other"), 10, nextTok)
	require.Error(t, err)

	// DeleteService removes Knative Service, managed Secrets, and PG catalog row so same service_id can be recreated immediately.
	require.NoError(t, svcUC.DeleteService(ctx, svcName, updated.GetEtag(), false))
	localCluster.mu.Lock()
	_, svcExists := localCluster.services[ns][svcName.Service]
	remaining = len(localCluster.secrets[ns])
	revisionCount := len(localCluster.revisions[ns])
	localCluster.mu.Unlock()
	require.False(t, svcExists)
	require.Zero(t, remaining)
	require.Zero(t, revisionCount)

	services := servingclient.NewForConfigOrDie(&rest.Config{Host: localCluster.srv.URL}).Services(ns)
	foreign, err := services.Create(ctx, &servingv1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: svcName.Service, Annotations: knSvc.Annotations},
		Spec:       knSvc.Spec,
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = svcUC.CreateService(ctx, svcName, preparedCreate)
	require.ErrorIs(t, err, biz.ErrConflict)
	localCluster.mu.Lock()
	remaining = len(localCluster.secrets[ns])
	untouched := localCluster.services[ns][svcName.Service]
	localCluster.mu.Unlock()
	require.Zero(t, remaining)
	require.NotNil(t, untouched)
	require.Equal(t, foreign.UID, untouched.UID)
	require.NoError(t, services.Delete(ctx, foreign.Name, *metav1.NewPreconditionDeleteOptions(string(foreign.UID))))

	recreated, err := svcUC.CreateService(ctx, svcName, preparedCreate)
	require.NoError(t, err)
	require.NotEqual(t, created.GetUid(), recreated.GetUid())
	localCluster.mu.Lock()
	replacement := localCluster.services[ns][svcName.Service]
	localCluster.mu.Unlock()
	require.NotEqual(t, knSvc.UID, replacement.UID)
	require.NotEqual(t, envSec.Name, requireEnvSnapshotRef(t, replacement.Spec.Template.Spec, "STRIPE_KEY"))
	require.NotEqual(t, regSec.Name, replacement.Spec.Template.Spec.ImagePullSecrets[0].Name)
}

func TestDataMultiRegionDegradationEventsAndMultiPodLogStreaming(t *testing.T) {
	t.Parallel()

	svcUC, revUC, localCluster, asiaCluster := setupDataTestEnv(t)
	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	ctx := t.Context()
	projID := "proj-multi"

	prep, err := plan.PrepareCreate(&cloudrunv1.Service{
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{Image: proto.String("ghcr.io/acme/web:v1")},
		},
	})
	require.NoError(t, err)

	localName := cloudrunv1.NewServiceName(projID, "local", "web-local")
	asiaName := cloudrunv1.NewServiceName(projID, "asia-east1", "web-asia")
	_, err = svcUC.CreateService(ctx, localName, prep)
	require.NoError(t, err)
	_, err = svcUC.CreateService(ctx, asiaName, prep)
	require.NoError(t, err)

	// Quota exceeded maps to ErrQuotaExceeded (429), and rolls back PG catalog entry.
	localCluster.quotaReject.Store(true)
	_, err = svcUC.CreateService(ctx, cloudrunv1.NewServiceName(projID, "local", "quota-blocked"), prep)
	require.ErrorIs(t, err, biz.ErrQuotaExceeded)
	localCluster.quotaReject.Store(false)

	// Simulate regional outage in asia-east1:
	// - Single-resource GetService returns 503 ErrClusterUnavailable;
	// - Cross-location ListServices ("projects/proj-multi/locations/-") succeeds with degraded ClusterUnavailable Condition!
	asiaCluster.unavailable.Store(true)
	_, err = svcUC.GetService(ctx, asiaName)
	require.ErrorIs(t, err, biz.ErrClusterUnavailable)

	wildcardLoc := locationv1.NewLocationName(projID, "-")
	listQuery, err := plan.PrepareList(corecrud.ListInput{
		Collection:   wildcardLoc.MustFormat() + "/services",
		IncludeTotal: true,
	})
	require.NoError(t, err)
	listRes, err := svcUC.ListServices(ctx, wildcardLoc, listQuery)
	require.NoError(t, err)
	require.Len(t, listRes.Items(), 2)
	total, hasTotal := listRes.TotalSize()
	require.True(t, hasTotal)
	require.Equal(t, int64(2), total)

	foundDegraded := false
	foundHealthy := false
	for _, item := range listRes.Items() {
		if item.GetName() == asiaName.MustFormat() {
			foundDegraded = true
			require.False(t, item.GetReconciling())
			require.Len(t, item.GetConditions(), 1)
			require.Equal(t, "ClusterUnavailable", item.GetConditions()[0].GetReason())
			require.Equal(t, cloudrunv1.ConditionStatus_CONDITION_STATUS_UNKNOWN, item.GetConditions()[0].GetStatus())
		}
		if item.GetName() == localName.MustFormat() {
			foundHealthy = true
			require.NotEmpty(t, item.GetUri())
		}
	}
	require.True(t, foundDegraded)
	require.True(t, foundHealthy)

	// Simulate out-of-band Knative Service drift on a healthy reachable cluster:
	// ListServices must report Ready=FALSE (Reason=ServiceNotFound), distinct from ClusterUnavailable!
	driftName := cloudrunv1.NewServiceName(projID, "local", "web-drift")
	driftedCreated, err := svcUC.CreateService(ctx, driftName, prep)
	require.NoError(t, err)
	ns, err := k8s.WorkloadNamespaceName(projID)
	require.NoError(t, err)
	localCluster.mu.Lock()
	delete(localCluster.services[ns], "web-drift")
	localCluster.mu.Unlock()

	localLoc := locationv1.NewLocationName(projID, "local")
	localListQuery, err := plan.PrepareList(corecrud.ListInput{
		Collection: localLoc.MustFormat() + "/services",
	})
	require.NoError(t, err)
	localListRes, err := svcUC.ListServices(ctx, localLoc, localListQuery)
	require.NoError(t, err)
	foundDrift := false
	for _, item := range localListRes.Items() {
		if item.GetName() == driftName.MustFormat() {
			foundDrift = true
			require.Len(t, item.GetConditions(), 1)
			require.Equal(t, "ServiceNotFound", item.GetConditions()[0].GetReason())
			require.Equal(t, cloudrunv1.ConditionStatus_CONDITION_STATUS_FALSE, item.GetConditions()[0].GetStatus())
		}
	}
	require.True(t, foundDrift)
	require.NoError(t, svcUC.DeleteService(ctx, driftName, driftedCreated.GetEtag(), false))

	// Verify ListServiceEvents UID filtering & descending order, plus Revision cross-service guard and 5-pod log fan-in.
	revID := "web-local-00001"
	now := time.Now().UTC()

	localCluster.mu.Lock()
	// Seed another service's revision in the same Namespace to test cross-service isolation.
	localCluster.revisions[ns]["other-svc-00001"] = &servingv1.Revision{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "other-svc-00001",
			Namespace: ns,
			UID:       "rev-uid-other",
			Labels:    map[string]string{serving.ServiceLabelKey: "other-svc"},
		},
	}

	// Seed 7 active pods for web-local-00001 to verify max 5 pod log fan-in and >64KiB long stack line support.
	longLine := strings.Repeat("S", 100*1024)
	for i := 1; i <= 7; i++ {
		podName := fmt.Sprintf("web-local-00001-pod-%d", i)
		podUID := types.UID(fmt.Sprintf("pod-uid-%d", i))
		localCluster.pods[ns] = append(localCluster.pods[ns], &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              podName,
				Namespace:         ns,
				UID:               podUID,
				CreationTimestamp: metav1.NewTime(now.Add(time.Duration(i) * time.Second)),
				Labels: map[string]string{
					serving.ServiceLabelKey:  "web-local",
					serving.RevisionLabelKey: revID,
				},
			},
		})
		ts := now.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		msg := fmt.Sprintf("boot-%d", i)
		if i == 7 {
			msg = longLine
		}
		localCluster.podLogs[podName] = []string{ts + " " + msg}
	}

	localCluster.events[ns] = []*corev1.Event{
		{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-old", UID: "ev-1"},
			InvolvedObject: corev1.ObjectReference{Kind: "Revision", Name: revID, UID: localCluster.revisions[ns][revID].UID},
			Type:           "Normal",
			Reason:         "Created",
			Message:        "Revision created",
			LastTimestamp:  metav1.NewTime(now.Add(-2 * time.Minute)),
		},
		{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-new", UID: "ev-2"},
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "web-local-00001-pod-7", UID: "pod-uid-7"},
			Type:           "Warning",
			Reason:         "BackOff",
			Message:        "Back-off restarting container",
			LastTimestamp:  metav1.NewTime(now),
		},
		{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-unrelated", UID: "ev-3"},
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "cloudsql-0", UID: "unrelated-uid"},
			Type:           "Warning",
			Reason:         "FailedMount",
			Message:        "Must not leak into web-local events",
			LastTimestamp:  metav1.NewTime(now.Add(time.Minute)),
		},
	}
	localCluster.mu.Unlock()

	events, err := svcUC.ListServiceEvents(ctx, localName)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, "BackOff", events[0].GetReason())
	require.Equal(t, "Created", events[1].GetReason())

	// Cross-service revision guessing under valid web-local parent returns ErrRevisionNotFound.
	_, err = revUC.GetRevision(ctx, cloudrunv1.NewRevisionName(projID, "local", "web-local", "other-svc-00001"))
	require.ErrorIs(t, err, biz.ErrRevisionNotFound)

	// WatchRevisionLogs without pod_name merges at most 5 newest pods (pods 3..7) and handles 100KiB line.
	revTarget := cloudrunv1.NewRevisionName(projID, "local", "web-local", revID)
	followFalse := false
	var entries []*cloudrunv1.LogEntry
	err = revUC.WatchRevisionLogs(ctx, revTarget, "", nil, nil, &followFalse, nil, func(e *cloudrunv1.LogEntry) error {
		entries = append(entries, e)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, entries, 5)

	seenPods := make(map[string]string, len(entries))
	for _, e := range entries {
		require.NotNil(t, e.GetTimestamp())
		seenPods[e.GetPodName()] = e.GetMessage()
	}
	require.NotContains(t, seenPods, "web-local-00001-pod-1")
	require.NotContains(t, seenPods, "web-local-00001-pod-2")
	require.Equal(t, longLine, seenPods["web-local-00001-pod-7"])

	localCluster.mu.Lock()
	for _, q := range localCluster.lastLogQueries {
		require.Contains(t, q, "container=user-container")
	}
	localCluster.mu.Unlock()

	// Client disconnection immediately cancels upstream follow streams.
	localCluster.holdFollow.Store(true)
	watchCtx, cancelWatch := context.WithCancel(ctx)
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- revUC.WatchRevisionLogs(watchCtx, revTarget, "web-local-00001-pod-7", nil, nil, nil, nil, func(*cloudrunv1.LogEntry) error {
			cancelWatch()
			return context.Canceled
		})
	}()
	require.ErrorIs(t, <-doneCh, context.Canceled)
	require.Eventually(t, func() bool {
		return localCluster.activeLogStreams.Load() == 0
	}, 2*time.Second, 10*time.Millisecond)
	localCluster.holdFollow.Store(false)

	// Cold-start WatchRevisionLogs (follow=true, desiredReplicas=1, 0 pods initially -> pod arrives shortly after) waits for pod,
	// whereas idle scale-to-zero (desiredReplicas=0, not reconciling) returns empty stream immediately.
	zeroReplicas := int32(0)
	oneReplica := int32(1)
	localCluster.mu.Lock()
	localCluster.revisions[ns]["web-local-00002"] = &servingv1.Revision{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "web-local-00002",
			Namespace:  ns,
			Generation: 1,
			Labels:     map[string]string{serving.ServiceLabelKey: "web-local"},
		},
		Status: servingv1.RevisionStatus{
			Status: duckv1.Status{
				ObservedGeneration: 1,
				Conditions:         duckv1.Conditions{{Type: servingv1.RevisionConditionReady, Status: corev1.ConditionTrue}},
			},
			DesiredReplicas: &zeroReplicas,
			ActualReplicas:  &zeroReplicas,
		},
	}
	localCluster.revisions[ns]["web-local-00003"] = &servingv1.Revision{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "web-local-00003",
			Namespace:  ns,
			Generation: 1,
			Labels:     map[string]string{serving.ServiceLabelKey: "web-local"},
		},
		Status: servingv1.RevisionStatus{
			Status: duckv1.Status{
				ObservedGeneration: 1,
				Conditions:         duckv1.Conditions{{Type: servingv1.RevisionConditionReady, Status: corev1.ConditionUnknown}},
			},
			DesiredReplicas: &oneReplica,
			ActualReplicas:  &zeroReplicas,
		},
	}
	localCluster.mu.Unlock()

	var idleEntries []*cloudrunv1.LogEntry
	err = revUC.WatchRevisionLogs(ctx, cloudrunv1.NewRevisionName(projID, "local", "web-local", "web-local-00002"), "", nil, nil, nil, nil, func(e *cloudrunv1.LogEntry) error {
		idleEntries = append(idleEntries, e)
		return nil
	})
	require.NoError(t, err)
	require.Empty(t, idleEntries)

	go func() {
		time.Sleep(80 * time.Millisecond)
		localCluster.mu.Lock()
		coldPod := "web-local-00003-pod-1"
		localCluster.pods[ns] = append(localCluster.pods[ns], &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              coldPod,
				Namespace:         ns,
				CreationTimestamp: metav1.NewTime(time.Now().UTC()),
				Labels: map[string]string{
					serving.ServiceLabelKey:  "web-local",
					serving.RevisionLabelKey: "web-local-00003",
				},
			},
		})
		localCluster.podLogs[coldPod] = []string{time.Now().UTC().Format(time.RFC3339Nano) + " cold-start-ready"}
		localCluster.mu.Unlock()
	}()

	var coldEntries []*cloudrunv1.LogEntry
	err = revUC.WatchRevisionLogs(ctx, cloudrunv1.NewRevisionName(projID, "local", "web-local", "web-local-00003"), "", nil, nil, nil, nil, func(e *cloudrunv1.LogEntry) error {
		coldEntries = append(coldEntries, e)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, coldEntries, 1)
	require.Equal(t, "cold-start-ready", coldEntries[0].GetMessage())
}
