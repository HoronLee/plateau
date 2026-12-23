package data

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	corecrud "github.com/Servora-Kit/servora/crud"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
	servingclient "knative.dev/serving/pkg/client/clientset/versioned"
)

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

var eventClause = regexp.MustCompile(`^(revision|type|revision_not_created)\s*=\s*(?:"([^"\s]+)"|(true))$`)

type eventFilter struct {
	revision, level string
	missing         bool
}

func parseEventFilter(parent cloudrunv1.ServiceName, raw string) (eventFilter, error) {
	var f eventFilter
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return f, nil
	}
	for _, part := range strings.Split(raw, " AND ") {
		m := eventClause.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil {
			return f, biz.InvalidSpecf("invalid service event filter")
		}
		switch m[1] {
		case "revision":
			name, err := cloudrunv1.ParseRevisionName(m[2])
			if err != nil || name.ContainsWildcard() || name.ServiceName() != parent || f.missing || f.revision != "" {
				return f, biz.InvalidSpecf("invalid revision filter")
			}
			f.revision = name.MustFormat()
		case "revision_not_created":
			if m[3] != "true" || f.revision != "" || f.missing {
				return f, biz.InvalidSpecf("invalid revision_not_created filter")
			}
			f.missing = true
		case "type":
			if f.level != "" || m[2] != corev1.EventTypeWarning && m[2] != corev1.EventTypeNormal {
				return f, biz.InvalidSpecf("invalid event type filter")
			}
			f.level = m[2]
		}
	}
	return f, nil
}

func extractEventTimestamps(ev *corev1.Event) (time.Time, time.Time) {
	first := ev.FirstTimestamp.Time
	if first.IsZero() {
		first = ev.EventTime.Time
	}
	if first.IsZero() {
		first = ev.CreationTimestamp.Time
	}
	last := ev.LastTimestamp.Time
	if ev.Series != nil && ev.Series.LastObservedTime.After(last) {
		last = ev.Series.LastObservedTime.Time
	}
	if last.IsZero() {
		last = ev.EventTime.Time
	}
	if last.IsZero() {
		last = first
	}
	return first, last
}

func managedConfiguration(cfg *servingv1.Configuration) bool {
	ref := metav1.GetControllerOf(cfg)
	return cfg.UID != "" && cfg.Generation > 0 && cfg.Annotations[annotationServiceUID] != "" &&
		cfg.Labels[k8s.LabelManagedBy] == k8s.ManagedByPlateau && cfg.Name == cfg.Labels[labelCloudRunService] &&
		ref != nil && ref.Kind == "Service" && ref.UID != "" && ref.Name == cfg.Name &&
		string(ref.UID) == cfg.Labels[serving.ServiceUIDLabelKey] && cfg.Labels[serving.ServiceLabelKey] == cfg.Name
}

func projectServiceEvent(ev *corev1.Event, rev *cloudrunv1.Revision) *cloudrunv1.ServiceEvent {
	first, last := extractEventTimestamps(ev)
	count := max(ev.Count, 1)
	if ev.Series != nil {
		count = max(count, ev.Series.Count)
	}
	diag, internal := eventDiagnostic(ev, rev)
	return &cloudrunv1.ServiceEvent{
		Uid:                string(ev.UID),
		InvolvedKind:       ev.InvolvedObject.Kind,
		InvolvedName:       ev.InvolvedObject.Name,
		Type:               ev.Type,
		Reason:             ev.Reason,
		Message:            sanitizedMessage(ev.Message),
		Count:              count,
		FirstTime:          k8s.ProtoTimestamp(first),
		LastTime:           k8s.ProtoTimestamp(last),
		Revision:           rev.GetName(),
		RevisionNotCreated: rev == nil && creationWarning(ev),
		InternalProbe:      internal,
		Diagnostic:         diag,
	}
}

type eventOwner struct {
	kind, name string
	revision   *cloudrunv1.Revision
}

func (owner eventOwner) matches(ev *corev1.Event, namespace string) bool {
	ref := ev.InvolvedObject
	return ev.UID != "" && ref.UID != "" && owner.kind != "" && owner.kind == ref.Kind && owner.name == ref.Name &&
		(ev.Namespace == "" || ev.Namespace == namespace) && (ref.Namespace == "" || ref.Namespace == namespace)
}

func creationWarning(ev *corev1.Event) bool {
	return ev.InvolvedObject.Kind == "Configuration" && (ev.Reason == "CreationFailed" ||
		ev.Reason == "InternalError" && strings.HasPrefix(ev.Message, "failed to create Revision:"))
}

func (f eventFilter) matches(e *cloudrunv1.ServiceEvent) bool {
	return (f.level == "" || e.Type == f.level) && (f.revision == "" || e.Revision == f.revision) && (!f.missing || e.RevisionNotCreated)
}

func (r *serviceRepo) ListServiceEvents(ctx context.Context, name cloudrunv1.ServiceName, uid string, query biz.EventListQuery) (biz.EventPage, error) {
	filter, err := parseEventFilter(name, query.Filter)
	if err != nil {
		return biz.EventPage{}, err
	}
	byID := make(map[string]*cloudrunv1.ServiceEvent)
	if err := r.liveEvents(ctx, name, uid, filter, byID); err != nil {
		return biz.EventPage{}, err
	}
	items := make([]*cloudrunv1.ServiceEvent, 0, len(byID))
	for _, e := range byID {
		if filter.matches(e) {
			items = append(items, e)
		}
	}
	scope := "events/" + uid + "/" + filter.level + "/" + filter.revision
	if filter.missing {
		scope += "missing"
	}
	page, next, err := pageHistory(items, scope, query.PageToken, int(query.PageSize), func(e *cloudrunv1.ServiceEvent) (int64, string) {
		return e.GetLastTime().AsTime().UnixNano(), e.GetUid()
	})
	if err != nil {
		return biz.EventPage{}, err
	}
	return biz.EventPage{Events: page, NextPageToken: next}, nil
}

func (r *serviceRepo) liveEvents(ctx context.Context, name cloudrunv1.ServiceName, uid string, filter eventFilter, byID map[string]*cloudrunv1.ServiceEvent) error {
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	if err != nil {
		return biz.InvalidSpecf("%v", err)
	}
	core, client, err := r.data.clientsFor(name.Location)
	if err != nil {
		return translateK8sError(err)
	}
	svc, err := client.ServingV1().Services(ns).Get(ctx, name.Service, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return translateK8sError(err)
	}
	if !ownedService(svc, ns, name, uid) {
		return nil
	}

	var liveCfg *servingv1.Configuration
	if cfg, cfgErr := client.ServingV1().Configurations(ns).Get(ctx, name.Service, metav1.GetOptions{}); cfgErr == nil {
		if managedConfiguration(cfg) && cfg.Namespace == ns && cfg.Annotations[annotationServiceUID] == uid &&
			cfg.Annotations[k8s.MetadataKeyProjectID] == name.Project && matchesProject(cfg, name.Project) && metav1.IsControlledBy(cfg, svc) {
			liveCfg = cfg
		}
	} else if !apierrors.IsNotFound(cfgErr) {
		return translateK8sError(cfgErr)
	}

	opts := metav1.ListOptions{}
	if filter.level != "" {
		opts.FieldSelector = "type=" + filter.level
	}
	events, err := core.CoreV1().Events(ns).List(ctx, opts)
	if err != nil && !apierrors.IsNotFound(err) {
		return translateK8sError(err)
	}

	owners := map[types.UID]eventOwner{
		svc.UID: {kind: "Service", name: svc.Name},
	}
	if liveCfg != nil {
		owners[liveCfg.UID] = eventOwner{kind: "Configuration", name: liveCfg.Name}
	}

	var candidates []*corev1.Event
	var needRevisions, needPods, hasCreationWarning bool
	if events != nil {
		for i := range events.Items {
			ev := &events.Items[i]
			ref := ev.InvolvedObject
			if ev.UID == "" || ref.UID == "" || (filter.level != "" && ev.Type != filter.level) {
				continue
			}
			switch ref.Kind {
			case "Service", "Configuration":
				if ref.Name != name.Service {
					continue
				}
				if creationWarning(ev) {
					hasCreationWarning = true
				}
			case "Revision":
				needRevisions = true
			case "Pod":
				needRevisions = true
				needPods = true
			default:
				continue
			}
			candidates = append(candidates, ev)
		}
	}

	if needRevisions {
		if err := r.liveEventOwners(ctx, core, client, name, svc, owners, needPods); err != nil {
			return err
		}
	}
	for _, ev := range candidates {
		owner := owners[ev.InvolvedObject.UID]
		if !owner.matches(ev, ns) {
			continue
		}
		item := projectServiceEvent(ev, owner.revision)
		if !filter.matches(item) {
			continue
		}
		if prev := byID[item.Uid]; prev == nil || prev.Count < item.Count || prev.GetLastTime().AsTime().Before(item.GetLastTime().AsTime()) {
			byID[item.Uid] = item
		}
	}

	// If the current Configuration failed before creating a Revision and its K8s Event already expired,
	// surface the active Configuration condition directly while it remains the live generation.
	if !hasCreationWarning && liveCfg != nil && liveCfg.IsFailed() {
		if cond := liveCfg.Status.GetCondition(servingv1.ConfigurationConditionReady); cond != nil &&
			cond.Reason == "RevisionFailed" && strings.HasPrefix(cond.Message, "Revision creation failed") {
			at := k8s.ProtoTimestamp(cond.LastTransitionTime.Inner.Time)
			synthetic := &cloudrunv1.ServiceEvent{
				Uid:                string(liveCfg.UID) + "/" + strconv.FormatInt(liveCfg.Generation, 10),
				InvolvedKind:       "Configuration",
				InvolvedName:       liveCfg.Name,
				Type:               corev1.EventTypeWarning,
				Reason:             "CreationFailed",
				Message:            sanitizedMessage(cond.Message),
				Count:              1,
				FirstTime:          at,
				LastTime:           at,
				RevisionNotCreated: true,
				Diagnostic: &cloudrunv1.DeploymentDiagnostic{
					Reason:       cloudrunv1.DiagnosticReason_DIAGNOSTIC_REASON_CONFIGURATION_ERROR,
					ObservedTime: at,
				},
			}
			if filter.matches(synthetic) {
				byID[synthetic.Uid] = synthetic
			}
		}
	}
	return nil
}

func (r *serviceRepo) liveEventOwners(ctx context.Context, core kubernetes.Interface, client servingclient.Interface, name cloudrunv1.ServiceName, svc *servingv1.Service, owners map[types.UID]eventOwner, needPods bool) error {
	revs, err := ownedServiceRevisions(ctx, client, svc)
	if err != nil {
		return err
	}
	knRevsByUID := make(map[types.UID]*servingv1.Revision, len(revs))
	for i := range revs {
		v := &revs[i]
		knRevsByUID[v.UID] = v
		id := cloudrunv1.NewRevisionName(name.Project, name.Location, name.Service, v.Name)
		owners[v.UID] = eventOwner{kind: "Revision", name: v.Name, revision: projectKnativeRevision(id, v, r.data.cfg)}
	}
	if !needPods {
		return nil
	}
	live, err := core.CoreV1().Pods(svc.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: serving.ServiceUIDLabelKey + "=" + string(svc.UID),
	})
	if apierrors.IsNotFound(err) || live == nil {
		return nil
	}
	if err != nil {
		return translateK8sError(err)
	}
	for i := range live.Items {
		p := &live.Items[i]
		revUID := types.UID(p.Labels[serving.RevisionUID])
		knRev := knRevsByUID[revUID]
		if knRev != nil && ownedRevisionPod(svc, knRev, p) {
			owners[p.UID] = eventOwner{kind: "Pod", name: p.Name, revision: owners[revUID].revision}
		}
	}
	return nil
}
