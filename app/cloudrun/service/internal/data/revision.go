package data

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	"github.com/HoronLee/plateau/infra/k8s"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/types/known/timestamppb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

const (
	logScannerInitBuffer    = 64 * 1024
	logScannerMaxBuffer     = 256 * 1024
	logEntryChanBuffer      = 64
	coldStartLogWaitTimeout = 5 * time.Second
	coldStartLogPollPeriod  = 200 * time.Millisecond
)

type revisionCursor struct {
	Project   string `json:"p"`
	Location  string `json:"l"`
	Service   string `json:"s"`
	AfterTime int64  `json:"t"`
	AfterName string `json:"n"`
}

type revisionRepo struct {
	data *Data
}

// NewRevisionRepo constructs biz.RevisionRepo backed by regional Knative and Kubernetes APIs.
func NewRevisionRepo(data *Data) (biz.RevisionRepo, error) {
	if data == nil {
		return nil, fmt.Errorf("cloudrun revision repo: data is nil")
	}
	return &revisionRepo{data: data}, nil
}

func (r *revisionRepo) loadOwnedRevision(
	ctx context.Context,
	name cloudrunv1.RevisionName,
) (string, kubernetes.Interface, *servingv1.Revision, error) {
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	if err != nil {
		return "", nil, nil, biz.InvalidSpecf("%v", err)
	}
	coreClient, servingClient, err := r.data.clientsFor(name.Location)
	if err != nil {
		return "", nil, nil, translateK8sError(err)
	}
	rev, err := servingClient.ServingV1().Revisions(ns).Get(ctx, name.Revision, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", nil, nil, biz.ErrRevisionNotFound
	}
	if err != nil {
		return "", nil, nil, translateK8sError(err)
	}
	if rev.Labels[serving.ServiceLabelKey] != name.Service {
		return "", nil, nil, biz.ErrRevisionNotFound
	}
	return ns, coreClient, rev, nil
}

func (r *revisionRepo) GetRevision(ctx context.Context, name cloudrunv1.RevisionName) (*cloudrunv1.Revision, error) {
	_, _, rev, err := r.loadOwnedRevision(ctx, name)
	if err != nil {
		return nil, err
	}
	return projectKnativeRevision(name, rev, r.data.cfg), nil
}

func (r *revisionRepo) ListRevisions(
	ctx context.Context,
	parent cloudrunv1.ServiceName,
	pageSize int,
	pageToken string,
) ([]*cloudrunv1.Revision, string, error) {
	var cursor *revisionCursor
	if pageToken != "" {
		decoded, err := decodeRevisionCursor(pageToken, parent)
		if err != nil {
			return nil, "", corecrud.InvalidPageToken("page_token", "%v", err)
		}
		cursor = &decoded
	}

	ns, err := k8s.WorkloadNamespaceName(parent.Project)
	if err != nil {
		return nil, "", biz.InvalidSpecf("%v", err)
	}
	_, servingClient, err := r.data.clientsFor(parent.Location)
	if err != nil {
		return nil, "", translateK8sError(err)
	}
	list, err := servingClient.ServingV1().Revisions(ns).List(ctx, metav1.ListOptions{
		LabelSelector: serving.ServiceLabelKey + "=" + parent.Service,
	})
	if apierrors.IsNotFound(err) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", translateK8sError(err)
	}

	owned := make([]*servingv1.Revision, 0, len(list.Items))
	for i := range list.Items {
		item := &list.Items[i]
		if item.Labels[serving.ServiceLabelKey] == parent.Service {
			owned = append(owned, item)
		}
	}

	slices.SortFunc(owned, func(a, b *servingv1.Revision) int {
		at := a.CreationTimestamp.UnixNano()
		bt := b.CreationTimestamp.UnixNano()
		if at != bt {
			if bt > at {
				return 1
			}
			return -1
		}
		return strings.Compare(b.Name, a.Name)
	})

	filtered := make([]*servingv1.Revision, 0, len(owned))
	for _, item := range owned {
		if cursor != nil {
			ts := item.CreationTimestamp.UnixNano()
			if ts > cursor.AfterTime || (ts == cursor.AfterTime && item.Name >= cursor.AfterName) {
				continue
			}
		}
		filtered = append(filtered, item)
	}

	var nextToken string
	if len(filtered) > pageSize {
		last := filtered[pageSize-1]
		filtered = filtered[:pageSize]
		nextToken, err = encodeRevisionCursor(revisionCursor{
			Project:   parent.Project,
			Location:  parent.Location,
			Service:   parent.Service,
			AfterTime: last.CreationTimestamp.UnixNano(),
			AfterName: last.Name,
		})
		if err != nil {
			return nil, "", err
		}
	}

	out := make([]*cloudrunv1.Revision, 0, len(filtered))
	for _, item := range filtered {
		revName := cloudrunv1.NewRevisionName(parent.Project, parent.Location, parent.Service, item.Name)
		out = append(out, projectKnativeRevision(revName, item, r.data.cfg))
	}
	return out, nextToken, nil
}

func (r *revisionRepo) WatchRevisionLogs(
	ctx context.Context,
	name cloudrunv1.RevisionName,
	opts biz.LogWatchOptions,
	send func(*cloudrunv1.LogEntry) error,
) error {
	ns, coreClient, rev, err := r.loadOwnedRevision(ctx, name)
	if err != nil {
		return err
	}

	candidates, err := listRevisionCandidatePods(ctx, coreClient, ns, name.Revision, opts.PodName)
	if err != nil {
		return err
	}
	if len(candidates) == 0 && opts.Follow && !opts.Previous && revisionExpectsActivePods(rev, r.data.cfg) {
		waitCtx, cancelWait := context.WithTimeout(ctx, coldStartLogWaitTimeout)
		ticker := time.NewTicker(coldStartLogPollPeriod)
		for len(candidates) == 0 {
			select {
			case <-waitCtx.Done():
				ticker.Stop()
				cancelWait()
				return nil
			case <-ticker.C:
				candidates, err = listRevisionCandidatePods(ctx, coreClient, ns, name.Revision, opts.PodName)
				if err != nil {
					ticker.Stop()
					cancelWait()
					return err
				}
			}
		}
		ticker.Stop()
		cancelWait()
	}
	if len(candidates) == 0 {
		return nil
	}

	slices.SortFunc(candidates, func(a, b *corev1.Pod) int {
		at := a.CreationTimestamp.UnixNano()
		bt := b.CreationTimestamp.UnixNano()
		if at != bt {
			if bt > at {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Name, b.Name)
	})
	if opts.PodName == "" && len(candidates) > biz.MaxLogStreamPods {
		candidates = candidates[:biz.MaxLogStreamPods]
	}

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	entryCh := make(chan *cloudrunv1.LogEntry, logEntryChanBuffer)
	errCh := make(chan error, len(candidates))

	var wg sync.WaitGroup
	for _, pod := range candidates {
		podName := pod.Name
		wg.Go(func() {
			tail := opts.TailLines
			logOpts := &corev1.PodLogOptions{
				Container:    biz.UserContainerName,
				Follow:       opts.Follow,
				Previous:     opts.Previous,
				Timestamps:   true,
				TailLines:    &tail,
				SinceSeconds: opts.SinceSeconds,
			}
			rc, streamErr := openPodLogStream(streamCtx, coreClient, ns, podName, logOpts)
			if streamErr != nil {
				if streamCtx.Err() != nil || apierrors.IsBadRequest(streamErr) || apierrors.IsNotFound(streamErr) {
					return
				}
				errCh <- translateK8sError(streamErr)
				return
			}
			defer func() { _ = rc.Close() }()

			scanner := bufio.NewScanner(rc)
			scanner.Buffer(make([]byte, 0, logScannerInitBuffer), logScannerMaxBuffer)
			for scanner.Scan() {
				entry := parsePodLogLine(podName, scanner.Text())
				select {
				case entryCh <- entry:
				case <-streamCtx.Done():
					return
				}
			}
			if scanErr := scanner.Err(); scanErr != nil && streamCtx.Err() == nil {
				errCh <- translateK8sError(scanErr)
			}
		})
	}

	go func() {
		wg.Wait()
		close(entryCh)
	}()

	for entry := range entryCh {
		if sendErr := send(entry); sendErr != nil {
			cancel()
			return sendErr
		}
	}

	select {
	case streamErr := <-errCh:
		return streamErr
	default:
		return nil
	}
}

func listRevisionCandidatePods(
	ctx context.Context,
	coreClient kubernetes.Interface,
	ns, revisionName, podName string,
) ([]*corev1.Pod, error) {
	podList, err := coreClient.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{
		LabelSelector: serving.RevisionLabelKey + "=" + revisionName,
	})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, translateK8sError(err)
	}
	candidates := make([]*corev1.Pod, 0, len(podList.Items))
	for i := range podList.Items {
		pod := &podList.Items[i]
		if pod.Labels[serving.RevisionLabelKey] != revisionName {
			continue
		}
		if podName != "" && pod.Name != podName {
			continue
		}
		candidates = append(candidates, pod)
	}
	return candidates, nil
}

func revisionExpectsActivePods(rev *servingv1.Revision, cfg *conf.Cloudrun) bool {
	if isReconciling(rev.Generation, rev.Status.ObservedGeneration, rev.Status.Conditions) {
		return true
	}
	if rev.Status.DesiredReplicas == nil || *rev.Status.DesiredReplicas > 0 {
		return true
	}
	minInst, _ := parseScaleAnnotations(rev.Annotations, cfg)
	return minInst > 0
}

func openPodLogStream(
	ctx context.Context,
	coreClient kubernetes.Interface,
	ns, podName string,
	logOpts *corev1.PodLogOptions,
) (io.ReadCloser, error) {
	rc, err := coreClient.CoreV1().Pods(ns).GetLogs(podName, logOpts).Stream(ctx)
	if err == nil || !logOpts.Follow || logOpts.Previous || !apierrors.IsBadRequest(err) {
		return rc, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, coldStartLogWaitTimeout)
	defer cancel()
	ticker := time.NewTicker(coldStartLogPollPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return nil, err
		case <-ticker.C:
			rc, err = coreClient.CoreV1().Pods(ns).GetLogs(podName, logOpts).Stream(ctx)
			if err == nil || !apierrors.IsBadRequest(err) {
				return rc, err
			}
		}
	}
}

func (r *serviceRepo) ListServiceEvents(
	ctx context.Context,
	name cloudrunv1.ServiceName,
) ([]*cloudrunv1.ServiceEvent, error) {
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	if err != nil {
		return nil, biz.InvalidSpecf("%v", err)
	}
	coreClient, servingClient, err := r.data.clientsFor(name.Location)
	if err != nil {
		return nil, translateK8sError(err)
	}

	uidSet := make(map[types.UID]struct{})
	if knSvc, svcErr := servingClient.ServingV1().Services(ns).Get(ctx, name.Service, metav1.GetOptions{}); svcErr == nil {
		if knSvc.UID != "" {
			uidSet[knSvc.UID] = struct{}{}
		}
	} else if !apierrors.IsNotFound(svcErr) {
		return nil, translateK8sError(svcErr)
	}

	selector := serving.ServiceLabelKey + "=" + name.Service
	if revs, revErr := servingClient.ServingV1().Revisions(ns).List(ctx, metav1.ListOptions{LabelSelector: selector}); revErr == nil {
		for i := range revs.Items {
			if revs.Items[i].Labels[serving.ServiceLabelKey] == name.Service && revs.Items[i].UID != "" {
				uidSet[revs.Items[i].UID] = struct{}{}
			}
		}
	} else if !apierrors.IsNotFound(revErr) {
		return nil, translateK8sError(revErr)
	}

	if pods, podErr := coreClient.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector}); podErr == nil {
		for i := range pods.Items {
			if pods.Items[i].Labels[serving.ServiceLabelKey] == name.Service && pods.Items[i].UID != "" {
				uidSet[pods.Items[i].UID] = struct{}{}
			}
		}
	} else if !apierrors.IsNotFound(podErr) {
		return nil, translateK8sError(podErr)
	}

	evList, err := coreClient.CoreV1().Events(ns).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, translateK8sError(err)
	}

	type timedEvent struct {
		lastTime time.Time
		proto    *cloudrunv1.ServiceEvent
	}
	matched := make([]timedEvent, 0)
	for i := range evList.Items {
		ev := &evList.Items[i]
		_, byUID := uidSet[ev.InvolvedObject.UID]
		byServiceRef := ev.InvolvedObject.Kind == "Service" && ev.InvolvedObject.Name == name.Service
		if !byUID && !byServiceRef {
			continue
		}
		firstTime, lastTime := extractEventTimestamps(ev)
		count := ev.Count
		if count == 0 && ev.Series != nil {
			count = ev.Series.Count
		}
		if count == 0 {
			count = 1
		}
		dto := &cloudrunv1.ServiceEvent{
			Uid:          string(ev.UID),
			InvolvedKind: ev.InvolvedObject.Kind,
			InvolvedName: ev.InvolvedObject.Name,
			Type:         ev.Type,
			Reason:       ev.Reason,
			Message:      ev.Message,
			Count:        count,
		}
		if !firstTime.IsZero() {
			dto.FirstTime = timestamppb.New(firstTime)
		}
		if !lastTime.IsZero() {
			dto.LastTime = timestamppb.New(lastTime)
		}
		matched = append(matched, timedEvent{lastTime: lastTime, proto: dto})
	}

	slices.SortFunc(matched, func(a, b timedEvent) int {
		if !a.lastTime.Equal(b.lastTime) {
			if b.lastTime.After(a.lastTime) {
				return 1
			}
			return -1
		}
		return strings.Compare(b.proto.GetUid(), a.proto.GetUid())
	})
	if len(matched) > biz.MaxServiceEvents {
		matched = matched[:biz.MaxServiceEvents]
	}

	out := make([]*cloudrunv1.ServiceEvent, len(matched))
	for i, item := range matched {
		out[i] = item.proto
	}
	return out, nil
}

func extractEventTimestamps(ev *corev1.Event) (time.Time, time.Time) {
	first := ev.FirstTimestamp.Time
	if first.IsZero() && !ev.EventTime.IsZero() {
		first = ev.EventTime.Time
	}
	if first.IsZero() {
		first = ev.CreationTimestamp.Time
	}

	last := ev.LastTimestamp.Time
	if ev.Series != nil && ev.Series.LastObservedTime.After(last) {
		last = ev.Series.LastObservedTime.Time
	}
	if last.IsZero() && !ev.EventTime.IsZero() {
		last = ev.EventTime.Time
	}
	if last.IsZero() {
		last = first
	}
	return first, last
}

func projectKnativeRevision(name cloudrunv1.RevisionName, rev *servingv1.Revision, cfg *conf.Cloudrun) *cloudrunv1.Revision {
	container := projectContainer(rev.Spec.Containers, cfg)
	minInst, maxInst := parseScaleAnnotations(rev.Annotations, cfg)
	concurrency, timeoutSec := projectConcurrencyAndTimeout(&rev.Spec, cfg)

	gen := rev.Generation
	if rawGen := rev.Labels[serving.ConfigurationGenerationLabelKey]; rawGen != "" {
		if parsed, err := strconv.ParseInt(rawGen, 10, 64); err == nil && parsed > 0 {
			gen = parsed
		}
	}

	var imageDigest string
	for _, cs := range rev.Status.ContainerStatuses {
		if cs.Name == biz.UserContainerName || imageDigest == "" {
			imageDigest = cs.ImageDigest
		}
	}

	var desiredReplicas, actualReplicas int32
	if rev.Status.DesiredReplicas != nil {
		desiredReplicas = *rev.Status.DesiredReplicas
	}
	if rev.Status.ActualReplicas != nil {
		actualReplicas = *rev.Status.ActualReplicas
	}

	active := actualReplicas > 0
	for _, cond := range rev.Status.Conditions {
		if cond.Type == servingv1.RevisionConditionActive {
			active = cond.Status == corev1.ConditionTrue
			break
		}
	}

	var createTime *timestamppb.Timestamp
	if !rev.CreationTimestamp.IsZero() {
		createTime = timestamppb.New(rev.CreationTimestamp.Time)
	}

	return &cloudrunv1.Revision{
		Name:                          name.MustFormat(),
		Uid:                           string(rev.UID),
		Generation:                    gen,
		Image:                         container.GetImage(),
		ImageDigest:                   imageDigest,
		Container:                     container,
		MinInstanceCount:              minInst,
		MaxInstanceCount:              maxInst,
		MaxInstanceRequestConcurrency: concurrency,
		TimeoutSeconds:                timeoutSec,
		DesiredReplicas:               desiredReplicas,
		ActualReplicas:                actualReplicas,
		Active:                        active,
		Reconciling:                   isReconciling(rev.Generation, rev.Status.ObservedGeneration, rev.Status.Conditions),
		Conditions:                    projectConditions(rev.Status.Conditions),
		CreateTime:                    createTime,
	}
}

func parsePodLogLine(podName, line string) *cloudrunv1.LogEntry {
	if tsToken, msg, ok := strings.Cut(line, " "); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, tsToken); err == nil {
			return &cloudrunv1.LogEntry{
				Timestamp: timestamppb.New(parsed),
				PodName:   podName,
				Message:   msg,
			}
		}
	}
	return &cloudrunv1.LogEntry{
		PodName: podName,
		Message: line,
	}
}

func encodeRevisionCursor(c revisionCursor) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("encode revision page_token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeRevisionCursor(token string, parent cloudrunv1.ServiceName) (revisionCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return revisionCursor{}, fmt.Errorf("malformed revision page_token")
	}
	var c revisionCursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return revisionCursor{}, fmt.Errorf("invalid revision page_token payload")
	}
	if c.Project != parent.Project || c.Location != parent.Location || c.Service != parent.Service || c.AfterName == "" {
		return revisionCursor{}, fmt.Errorf("page_token does not match target service scope")
	}
	return c, nil
}
