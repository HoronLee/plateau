package data

import (
	"context"
	"errors"
	"strings"
	"time"

	v1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent/service"
	"github.com/HoronLee/plateau/infra/logging"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/HoronLee/plateau/security"
	"google.golang.org/protobuf/types/known/timestamppb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

func (r *revisionRepo) ListRevisionLogs(ctx context.Context, name v1.RevisionName, catalogUID string, query biz.LogListQuery) (biz.LogPage, error) {
	s, err := r.selectLogs(ctx, name, catalogUID, query.PodUID)
	if err != nil {
		return biz.LogPage{}, err
	}
	filter := logging.Filter{
		Start:   query.StartTime,
		End:     query.EndTime,
		Keyword: query.Keyword,
	}
	page, err := r.data.logging.List(
		ctx,
		logging.Scope{Binding: s.binding, Targets: workloadLogTargets(s)},
		logging.ListRequest{Filter: filter, PageSize: int(query.PageSize), PageToken: query.PageToken},
	)
	if err != nil {
		return biz.LogPage{}, logReadError(ctx, err)
	}
	out := biz.LogPage{
		NextPageToken:      page.NextPageToken,
		RetentionStartTime: page.RetentionStart,
		Entries:            make([]*v1.LogEntry, 0, len(page.Records)),
	}
	prevTargets, prevErr := previousLogTargets(ctx, s)
	if prevErr == nil && len(prevTargets) > 0 {
		out.HasPrevious, err = r.data.logging.Exists(ctx, logging.Scope{Binding: s.binding, Targets: prevTargets}, filter)
		if err != nil {
			return biz.LogPage{}, logReadError(ctx, err)
		}
	}
	if err := r.data.checkLogAccess(ctx, s.serviceUID); err != nil {
		return biz.LogPage{}, err
	}
	for _, item := range page.Records {
		out.Entries = append(out.Entries, applicationEntry(item))
	}
	return out, nil
}

func (r *revisionRepo) WatchRevisionLogs(ctx context.Context, name v1.RevisionName, catalogUID string, query biz.LogWatchQuery, onPoll func() error, send func(*v1.LogEntry) error) error {
	s, err := r.selectLogs(ctx, name, catalogUID, query.PodUID)
	if err != nil {
		return err
	}

	var callbackErr error
	resolve := func(ctx context.Context) (logging.Scope, error) {
		callbackErr = r.data.checkLogAccess(ctx, s.serviceUID)
		if callbackErr != nil {
			return logging.Scope{}, callbackErr
		}
		var targets []logging.Target
		if query.Previous {
			targets, err = previousLogTargets(ctx, s)
			if err != nil {
				callbackErr = err
				return logging.Scope{}, err
			}
		} else {
			targets = workloadLogTargets(s)
		}
		callbackErr = onPoll()
		if callbackErr != nil {
			return logging.Scope{}, callbackErr
		}
		return logging.Scope{Binding: s.binding, Targets: targets}, nil
	}

	// Recheck during bursts for deletions on another replica.
	var checked time.Time
	emit := func(item logging.Record) error {
		if time.Since(checked) >= time.Second {
			callbackErr = r.data.checkLogAccess(ctx, s.serviceUID)
			if callbackErr != nil {
				return callbackErr
			}
			checked = time.Now()
		}
		callbackErr = send(applicationEntry(item))
		return callbackErr
	}

	opts := logging.WatchRequest{
		Filter: logging.Filter{
			Start:   query.StartTime,
			End:     query.EndTime,
			Keyword: query.Keyword,
		},
		TailLines: int(query.TailLines),
		Since:     query.Since,
		Follow:    query.Follow,
	}
	err = r.data.logging.Watch(ctx, resolve, opts, emit)
	if callbackErr != nil {
		return callbackErr
	}
	if err != nil {
		return logReadError(ctx, err)
	}
	return nil
}

type logSelection struct {
	serviceUID, clusterUID, revisionUID, podUID, binding string
	coreClient                                           kubernetes.Interface
	svc                                                  *servingv1.Service
	rev                                                  *servingv1.Revision
}

func (r *revisionRepo) selectLogs(ctx context.Context, name v1.RevisionName, catalogUID, podUID string) (*logSelection, error) {
	region, svc, rev, err := r.data.liveOwnedRevision(ctx, name, catalogUID)
	if err != nil {
		return nil, err
	}
	clusterUID, err := r.data.pool.ClusterUID(ctx, name.Location, ns.CloudRun.Product)
	if err != nil {
		return nil, errors.Join(biz.ErrClusterUnavailable, err)
	}
	revisionUID := string(rev.UID)
	actor, _ := security.ActorFrom(ctx)
	return &logSelection{
		serviceUID:  catalogUID,
		clusterUID:  clusterUID,
		revisionUID: revisionUID,
		podUID:      podUID,
		binding:     strings.Join([]string{string(actor.Type), actor.ID, name.MustFormat(), catalogUID, clusterUID, revisionUID, podUID}, "\x00"),
		coreClient:  region.core,
		svc:         svc,
		rev:         rev,
	}, nil
}

func (d *Data) checkLogAccess(ctx context.Context, serviceUID string) error {
	exists, err := d.ent.Service.Query().Where(service.ID(serviceUID)).Exist(ctx)
	if err != nil {
		return translateEntError(err)
	}
	if !exists {
		return biz.ErrNotFound
	}
	return nil
}

func workloadLogTargets(s *logSelection) []logging.Target {
	return []logging.Target{{
		ClusterUID:  s.clusterUID,
		ResourceUID: s.revisionUID,
		Container:   biz.UserContainerName,
		PodUID:      s.podUID,
	}}
}

// Select the previous application run strictly from live Pod restart counts,
// never inferring restart history from stored ClickHouse records.
func previousLogTargets(ctx context.Context, s *logSelection) ([]logging.Target, error) {
	if s.coreClient == nil {
		return nil, nil
	}
	pods, err := s.coreClient.CoreV1().Pods(s.svc.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: serving.RevisionUID + "=" + s.revisionUID,
	})
	if apierrors.IsNotFound(err) || pods == nil {
		if s.podUID != "" {
			return nil, biz.InvalidSpecf("pod_uid does not identify a restarted live pod of this revision")
		}
		return nil, nil
	}
	if err != nil {
		return nil, translateK8sError(err)
	}
	var targets []logging.Target
	matchedPod := false
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !ownedRevisionPod(s.svc, s.rev, pod) {
			continue
		}
		if s.podUID != "" && string(pod.UID) != s.podUID {
			continue
		}
		matchedPod = true
		app := userContainerStatus(pod)
		if app == nil || app.RestartCount <= 0 {
			continue
		}
		restart := uint32(app.RestartCount - 1)
		targets = append(targets, logging.Target{
			ClusterUID:  s.clusterUID,
			ResourceUID: s.revisionUID,
			Container:   biz.UserContainerName,
			PodUID:      string(pod.UID),
			Restart:     &restart,
		})
	}
	if s.podUID != "" && (!matchedPod || len(targets) == 0) {
		return nil, biz.InvalidSpecf("pod_uid does not identify a restarted live pod of this revision")
	}
	return targets, nil
}

func applicationEntry(item logging.Record) *v1.LogEntry {
	out := &v1.LogEntry{
		Uid:       item.ID,
		PodUid:    item.PodUID,
		PodName:   item.PodName,
		Message:   item.Body,
		Timestamp: timestamppb.New(item.Time),
	}
	switch item.Stream {
	case "stdout":
		out.Stream = v1.LogStream_LOG_STREAM_STDOUT
	case "stderr":
		out.Stream = v1.LogStream_LOG_STREAM_STDERR
	}
	return out
}

func logReadError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, logging.ErrInvalidArgument) {
		return biz.InvalidSpecf("invalid log filters or page token")
	}
	return errors.Join(biz.ErrLogUnavailable, err)
}
