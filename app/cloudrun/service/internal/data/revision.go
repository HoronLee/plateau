package data

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	"github.com/HoronLee/plateau/infra/k8s"
	corecrud "github.com/Servora-Kit/servora/crud"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
	servingclient "knative.dev/serving/pkg/client/clientset/versioned"
)

type revisionRepo struct{ data *Data }

func NewRevisionRepo(data *Data) (biz.RevisionRepo, error) {
	if data == nil {
		return nil, fmt.Errorf("cloudrun revision repo: data is nil")
	}
	return &revisionRepo{data: data}, nil
}

// A cursor only selects a position inside an already authorized resource and filter.
type historyCursor struct {
	Scope string `json:"s"`
	Time  int64  `json:"t"`
	Key   string `json:"k"`
}

func pageHistory[T any](items []T, scope, token string, size int, key func(T) (int64, string)) ([]T, string, error) {
	var after historyCursor
	if token != "" {
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || json.Unmarshal(raw, &after) != nil || after.Scope != scope || after.Key == "" {
			return nil, "", corecrud.InvalidPageToken("page_token", "page_token does not match the requested history")
		}
	}
	slices.SortFunc(items, func(a, b T) int {
		at, ak := key(a)
		bt, bk := key(b)
		return cmp.Or(cmp.Compare(bt, at), cmp.Compare(bk, ak))
	})
	if token != "" {
		for len(items) > 0 {
			ts, k := key(items[0])
			if ts < after.Time || ts == after.Time && k < after.Key {
				break
			}
			items = items[1:]
		}
	}
	if len(items) <= size {
		return items, "", nil
	}
	ts, k := key(items[size-1])
	raw, err := json.Marshal(historyCursor{Scope: scope, Time: ts, Key: k})
	if err != nil {
		return nil, "", err
	}
	return items[:size], base64.RawURLEncoding.EncodeToString(raw), nil
}

func ownedRevision(svc *servingv1.Service, rev *servingv1.Revision) bool {
	return svc.UID != "" && rev.UID != "" && (rev.Namespace == "" || rev.Namespace == svc.Namespace) &&
		rev.Labels[serving.ServiceLabelKey] == svc.Name && rev.Labels[serving.ServiceUIDLabelKey] == string(svc.UID) &&
		matchesProject(rev, svc.Annotations[k8s.MetadataKeyProjectID])
}

func ownedRevisionPod(svc *servingv1.Service, rev *servingv1.Revision, pod *corev1.Pod) bool {
	return pod.UID != "" &&
		(pod.Namespace == "" || pod.Namespace == svc.Namespace) &&
		pod.Labels[serving.ServiceUIDLabelKey] == string(svc.UID) &&
		(pod.Labels[serving.ServiceLabelKey] == "" || pod.Labels[serving.ServiceLabelKey] == svc.Name) &&
		pod.Labels[serving.RevisionUID] == string(rev.UID) &&
		(pod.Labels[serving.RevisionLabelKey] == "" || pod.Labels[serving.RevisionLabelKey] == rev.Name) &&
		matchesProject(pod, svc.Annotations[k8s.MetadataKeyProjectID])
}

func (d *Data) liveOwnedRevision(
	ctx context.Context,
	name cloudrunv1.RevisionName,
	serviceUID string,
) (kubernetes.Interface, servingclient.Interface, *servingv1.Service, *servingv1.Revision, error) {
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	if err != nil {
		return nil, nil, nil, nil, biz.InvalidSpecf("%v", err)
	}
	coreClient, servingClient, err := d.clientsFor(name.Location)
	if err != nil {
		return nil, nil, nil, nil, translateK8sError(err)
	}
	svc, err := servingClient.ServingV1().Services(ns).Get(ctx, name.Service, metav1.GetOptions{})
	if err != nil {
		return nil, nil, nil, nil, translateK8sError(err)
	}
	if !ownedService(svc, ns, name.ServiceName(), serviceUID) {
		return nil, nil, nil, nil, biz.ErrRevisionNotFound
	}
	rev, err := servingClient.ServingV1().Revisions(ns).Get(ctx, name.Revision, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil, nil, nil, biz.ErrRevisionNotFound
	}
	if err != nil {
		return nil, nil, nil, nil, translateK8sError(err)
	}
	if !ownedRevision(svc, rev) {
		return nil, nil, nil, nil, biz.ErrRevisionNotFound
	}
	return coreClient, servingClient, svc, rev, nil
}

func ownedServiceRevisions(ctx context.Context, client servingclient.Interface, svc *servingv1.Service) ([]servingv1.Revision, error) {
	list, err := client.ServingV1().Revisions(svc.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: serving.ServiceUIDLabelKey + "=" + string(svc.UID),
	})
	if apierrors.IsNotFound(err) || list == nil {
		return nil, nil
	}
	if err != nil {
		return nil, translateK8sError(err)
	}
	out := make([]servingv1.Revision, 0, len(list.Items))
	for i := range list.Items {
		if ownedRevision(svc, &list.Items[i]) {
			out = append(out, list.Items[i])
		}
	}
	return out, nil
}

func (r *revisionRepo) GetRevision(ctx context.Context, name cloudrunv1.RevisionName, uid string) (*cloudrunv1.Revision, error) {
	coreClient, servingClient, svc, rev, err := r.data.liveOwnedRevision(ctx, name, uid)
	if err != nil {
		return nil, err
	}
	out := projectKnativeRevision(name, rev, r.data.cfg)
	if !readyPhase(out.Deployment.GetPhase()) {
		allRevs, listErr := ownedServiceRevisions(ctx, servingClient, svc)
		if listErr == nil {
			r.data.enrichNonReadyRevision(ctx, coreClient, svc, rev, out, allRevs)
		}
	}
	return out, nil
}

func (r *revisionRepo) ListRevisions(ctx context.Context, parent cloudrunv1.ServiceName, uid string, pageSize int, pageToken string) ([]*cloudrunv1.Revision, string, error) {
	ns, err := k8s.WorkloadNamespaceName(parent.Project)
	if err != nil {
		return nil, "", biz.InvalidSpecf("%v", err)
	}
	coreClient, servingClient, err := r.data.clientsFor(parent.Location)
	if err != nil {
		return nil, "", translateK8sError(err)
	}
	svc, err := servingClient.ServingV1().Services(ns).Get(ctx, parent.Service, metav1.GetOptions{})
	if err != nil {
		return nil, "", translateK8sError(err)
	}
	if !ownedService(svc, ns, parent, uid) {
		return nil, "", biz.ErrNotFound
	}
	allRevs, err := ownedServiceRevisions(ctx, servingClient, svc)
	if err != nil {
		return nil, "", err
	}
	items := make([]*cloudrunv1.Revision, 0, len(allRevs))
	byUID := make(map[string]*servingv1.Revision, len(allRevs))
	for i := range allRevs {
		rev := &allRevs[i]
		name := cloudrunv1.NewRevisionName(parent.Project, parent.Location, parent.Service, rev.Name)
		items = append(items, projectKnativeRevision(name, rev, r.data.cfg))
		byUID[string(rev.UID)] = rev
	}
	page, token, err := pageHistory(items, "revisions/"+uid, pageToken, pageSize, func(rev *cloudrunv1.Revision) (int64, string) {
		return rev.GetCreateTime().AsTime().UnixNano(), rev.GetName()
	})
	if err != nil {
		return nil, "", err
	}
	for _, item := range page {
		if !readyPhase(item.Deployment.GetPhase()) {
			if knRev := byUID[item.GetUid()]; knRev != nil {
				r.data.enrichNonReadyRevision(ctx, coreClient, svc, knRev, item, allRevs)
			}
		}
	}
	return page, token, nil
}

func projectKnativeRevision(name cloudrunv1.RevisionName, rev *servingv1.Revision, cfg *conf.Cloudrun) *cloudrunv1.Revision {
	container := projectContainer(rev.Spec.Containers, cfg)
	minInst, maxInst := parseScaleAnnotations(rev.Annotations, cfg)
	concurrency, timeoutSec := projectConcurrencyAndTimeout(&rev.Spec, cfg)
	out := &cloudrunv1.Revision{
		Name: name.MustFormat(), Uid: string(rev.UID), Generation: revisionGeneration(rev), Image: container.GetImage(), Container: container,
		MinInstanceCount: minInst, MaxInstanceCount: maxInst, MaxInstanceRequestConcurrency: concurrency, TimeoutSeconds: timeoutSec,
		Reconciling: isReconciling(rev.Generation, rev.Status.ObservedGeneration, rev.Status.Conditions), Conditions: projectConditions(rev.Status.Conditions),
		ReplicaCountsKnown: rev.Status.DesiredReplicas != nil && rev.Status.ActualReplicas != nil,
		CreateTime:         k8s.ProtoTimestamp(rev.CreationTimestamp.Time),
	}
	for _, cs := range rev.Status.ContainerStatuses {
		if cs.Name == biz.UserContainerName || out.ImageDigest == "" {
			out.ImageDigest = cs.ImageDigest
		}
	}
	if rev.Status.DesiredReplicas != nil {
		out.DesiredReplicas = *rev.Status.DesiredReplicas
	}
	if rev.Status.ActualReplicas != nil {
		out.ActualReplicas = *rev.Status.ActualReplicas
	}
	out.Active = out.ActualReplicas > 0
	if cond := rev.Status.GetCondition(servingv1.RevisionConditionActive); cond != nil {
		out.Active = cond.Status == corev1.ConditionTrue
	}
	out.Deployment = deploymentStatus(rev, out)
	return out
}

func revisionGeneration(rev *servingv1.Revision) int64 {
	if generation, err := strconv.ParseInt(rev.Labels[serving.ConfigurationGenerationLabelKey], 10, 64); err == nil && generation > 0 {
		return generation
	}
	return 0
}
