package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	k8scrud "github.com/Servora-Kit/servora/infra/k8s/crud"
	"google.golang.org/protobuf/types/known/timestamppb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

const (
	lastAppliedConfigAnnotation = "kubectl.kubernetes.io/last-applied-configuration"
	maxInspectedResourceEvents  = 50
)

var nodeIPPattern = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)

type deploymentRepo struct {
	data       *Data
	argo       *ArgoCDClient
	argoBase   string
	listFields *slicecrud.ListFields[*devopsv1.Deployment]
}

// NewDeploymentRepo constructs the stateless DeploymentRepo backed by argocd-server's official API.
func NewDeploymentRepo(d *Data, argo *ArgoCDClient) (biz.DeploymentRepo, error) {
	listFields, err := slicecrud.NewListFields(
		slicecrud.FilterOrderProtoFields[*devopsv1.Deployment](
			devopsv1.DeploymentFields.ApplicationId,
			devopsv1.DeploymentFields.ApplicationDisplayName,
			devopsv1.DeploymentFields.Env,
			devopsv1.DeploymentFields.EnvDisplayName,
			devopsv1.DeploymentFields.Location,
			devopsv1.DeploymentFields.SyncState,
			devopsv1.DeploymentFields.HealthState,
			devopsv1.DeploymentFields.LastDeployedTime,
		),
		slicecrud.FilterProtoFields[*devopsv1.Deployment](
			devopsv1.DeploymentFields.ClusterUnreachable,
		),
		slicecrud.DefaultOrder[*devopsv1.Deployment](devopsv1.DeploymentFields.ApplicationId, corecrud.OrderAscending),
		slicecrud.ProtoCursorKey[*devopsv1.Deployment](devopsv1.DeploymentFields.Name, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("devops deployment repo: build list fields: %w", err)
	}
	return &deploymentRepo{
		data:       d,
		argo:       argo,
		argoBase:   strings.TrimRight(d.cfg.GetArgocdPublicUrl(), "/"),
		listFields: listFields,
	}, nil
}

func (r *deploymentRepo) ListDeployments(
	ctx context.Context,
	parent devopsv1.ApplicationName,
	envFilter string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.Deployment], error) {
	fingerprint := []byte(strings.Join([]string{
		"devops.deployments.v1",
		parent.Project,
		parent.Application,
		envFilter,
	}, "|"))

	projectNS, err := r.data.resolveProjectNamespace(ctx, parent.Project)
	if errors.Is(err, biz.ErrNotFound) {
		if parent.Application == "-" {
			return slicecrud.List(nil, query, r.listFields, fingerprint)
		}
		return corecrud.ListResult[*devopsv1.Deployment]{}, biz.ErrApplicationNotFound
	}
	if err != nil {
		return corecrud.ListResult[*devopsv1.Deployment]{}, err
	}

	var apps []devopsv1alpha1.Application
	if parent.Application == "-" {
		var list devopsv1alpha1.ApplicationList
		if err := r.data.client.List(ctx, &list, ctrlclient.InNamespace(projectNS)); err != nil {
			return corecrud.ListResult[*devopsv1.Deployment]{}, translateK8sError(err)
		}
		for i := range list.Items {
			if list.Items[i].DeletionTimestamp.IsZero() &&
				list.Items[i].Spec.Delivery != nil &&
				len(list.Items[i].Spec.Delivery.Targets) > 0 {
				apps = append(apps, list.Items[i])
			}
		}
	} else {
		var cr devopsv1alpha1.Application
		if err := k8scrud.Get(ctx, r.data.client, types.NamespacedName{Namespace: projectNS, Name: parent.Application}, &cr); err != nil {
			if errors.Is(err, k8scrud.ErrNotFound) {
				return corecrud.ListResult[*devopsv1.Deployment]{}, biz.ErrApplicationNotFound
			}
			return corecrud.ListResult[*devopsv1.Deployment]{}, translateK8sError(err)
		}
		if !cr.DeletionTimestamp.IsZero() {
			return corecrud.ListResult[*devopsv1.Deployment]{}, biz.ErrApplicationNotFound
		}
		apps = []devopsv1alpha1.Application{cr}
	}
	if len(apps) == 0 {
		return slicecrud.List(nil, query, r.listFields, fingerprint)
	}

	var envList devopsv1alpha1.EnvList
	if err := r.data.client.List(ctx, &envList, ctrlclient.InNamespace(projectNS)); err != nil && !apierrors.IsNotFound(err) {
		return corecrud.ListResult[*devopsv1.Deployment]{}, translateK8sError(err)
	}
	envsByName := make(map[string]*devopsv1alpha1.Env, len(envList.Items))
	for i := range envList.Items {
		envsByName[envList.Items[i].Name] = &envList.Items[i]
	}

	var connList devopsv1alpha1.RepoConnList
	if err := r.data.client.List(ctx, &connList, ctrlclient.InNamespace(projectNS)); err != nil && !apierrors.IsNotFound(err) {
		return corecrud.ListResult[*devopsv1.Deployment]{}, translateK8sError(err)
	}
	connsByName := make(map[string]*devopsv1alpha1.RepoConn, len(connList.Items))
	for i := range connList.Items {
		connsByName[connList.Items[i].Name] = &connList.Items[i]
	}

	argoItems, err := r.argo.listApplications(ctx, projectNS)
	if err != nil {
		return corecrud.ListResult[*devopsv1.Deployment]{}, err
	}
	argoByName := make(map[string]*argoApplication, len(argoItems))
	for i := range argoItems {
		argoByName[argoItems[i].Metadata.Name] = &argoItems[i]
	}

	var out []*devopsv1.Deployment
	for i := range apps {
		app := &apps[i]
		if app.Spec.Delivery == nil {
			continue
		}
		for _, target := range app.Spec.Delivery.Targets {
			if envFilter != "" && target.Env != envFilter {
				continue
			}
			envCR := envsByName[target.Env]
			connCR := connsByName[target.ConnRef]
			argoName := ns.ArgoApplicationName(parent.Project, app.Name, target.Env)
			argoApp := argoByName[argoName]
			if argoApp != nil {
				if err := verifyArgoOwnership(projectNS, app, target.Env, envCR, argoApp, argoName); err != nil {
					return corecrud.ListResult[*devopsv1.Deployment]{}, err
				}
			}
			out = append(out, r.buildDeploymentSummary(ctx, parent.Project, app, target, envCR, connCR, argoName, argoApp))
		}
	}

	return slicecrud.List(out, query, r.listFields, fingerprint)
}

func (r *deploymentRepo) GetDeployment(
	ctx context.Context,
	name devopsv1.DeploymentName,
) (*devopsv1.Deployment, error) {
	resolved, err := r.resolveSingleTarget(ctx, name)
	if err != nil {
		return nil, err
	}

	dto := r.buildDeploymentSummary(
		ctx,
		name.Project,
		resolved.app,
		resolved.target,
		resolved.env,
		resolved.conn,
		resolved.argoName,
		resolved.argoApp,
	)
	if resolved.argoApp == nil {
		return dto, nil
	}

	tree, treeErr := r.argo.getResourceTree(ctx, resolved.argoName)
	if treeErr != nil {
		if errors.Is(treeErr, context.Canceled) || errors.Is(treeErr, context.DeadlineExceeded) {
			return nil, treeErr
		}
		dto.ClusterUnreachable = true
		dto.ClusterMessage = "读取目标环境资源树暂不可用"
	} else {
		built := assembleResourcesFromArgoTree(resolved.argoApp, tree, dto.TargetNamespace)
		dto.Resources = built.resources
		dto.Artifacts = mergeUniqueStrings(built.images, dto.Artifacts)
		dto.ExternalUrls = mergeUniqueStrings(dto.ExternalUrls, built.externalURLs)
		dto.InternalUrls = built.internalURLs
	}

	var entries []*devopsv1.DeploymentHistoryEntry
	for i, h := range resolved.argoApp.Status.History {
		entry := &devopsv1.DeploymentHistoryEntry{
			Id:          h.ID,
			Revision:    h.Revision,
			ResultState: devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNCED,
		}
		if t, err := time.Parse(time.RFC3339, h.DeployedAt); err == nil {
			entry.DeployTime = timestamppb.New(t)
		}
		if i == len(resolved.argoApp.Status.History)-1 && len(dto.Artifacts) > 0 {
			entry.Artifacts = slices.Clone(dto.Artifacts)
		}
		entries = append(entries, entry)
	}
	slices.Reverse(entries)

	if op := resolved.argoApp.Status.OperationState; op != nil &&
		(strings.EqualFold(op.Phase, "Failed") || strings.EqualFold(op.Phase, "Error")) {
		var opRev string
		if op.SyncResult != nil {
			opRev = op.SyncResult.Revision
		}
		var opTime *timestamppb.Timestamp
		if t, err := time.Parse(time.RFC3339, op.FinishedAt); err == nil {
			opTime = timestamppb.New(t)
		}
		entries = append([]*devopsv1.DeploymentHistoryEntry{{
			Id:          int64(len(entries) + 1),
			Revision:    opRev,
			ResultState: devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNC_FAILED,
			Message:     strings.TrimSpace(op.Message),
			DeployTime:  opTime,
		}}, entries...)
	}
	dto.History = entries
	return dto, nil
}

func (r *deploymentRepo) InspectDeploymentResource(
	ctx context.Context,
	name devopsv1.DeploymentName,
	target biz.DeploymentResourceKey,
) (*devopsv1.InspectDeploymentResourceResponse, error) {
	resolved, owned, err := r.resolveOwnedResource(ctx, name, target)
	if err != nil {
		return nil, err
	}

	resp := &devopsv1.InspectDeploymentResourceResponse{
		Group:        owned.proto.GetGroup(),
		Version:      owned.proto.GetVersion(),
		Kind:         owned.proto.GetKind(),
		ResourceName: owned.proto.GetResourceName(),
	}
	appendSyncFallback := func() {
		if cleaned := strings.TrimSpace(owned.syncMessage); len(resp.Events) == 0 && cleaned != "" {
			resp.Events = []*devopsv1.DeploymentResourceEvent{{
				Type:    corev1.EventTypeWarning,
				Reason:  "SyncError",
				Message: cleaned,
				Count:   1,
			}}
		}
	}
	if !owned.proto.GetLiveExists() {
		appendSyncFallback()
		return resp, nil
	}

	rawManifest, err := r.argo.getResource(ctx, resolved.argoName, argoResourceRef{
		Group:     owned.proto.GetGroup(),
		Version:   owned.proto.GetVersion(),
		Kind:      owned.proto.GetKind(),
		Namespace: owned.proto.GetNamespace(),
		Name:      owned.proto.GetResourceName(),
	})
	if err != nil {
		return nil, err
	}

	if trimmed := strings.TrimSpace(rawManifest); trimmed != "" {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			return nil, fmt.Errorf("unmarshal argocd resource manifest: %w", err)
		}
		if meta, ok := obj["metadata"].(map[string]any); ok {
			delete(meta, "managedFields")
			if anns, ok := meta["annotations"].(map[string]any); ok {
				delete(anns, lastAppliedConfigAnnotation)
				if len(anns) == 0 {
					delete(meta, "annotations")
				}
			}
		}
		if owned.proto.GetGroup() == "" && strings.EqualFold(owned.proto.GetKind(), "Secret") {
			for _, secretField := range []string{"data", "stringData"} {
				raw, exists := obj[secretField]
				if !exists {
					continue
				}
				m, ok := raw.(map[string]any)
				if !ok {
					delete(obj, secretField)
					continue
				}
				redacted := make(map[string]any, len(m))
				for k := range m {
					redacted[k] = "<redacted>"
				}
				obj[secretField] = redacted
			}
		}
		var hasPrev bool
		if owned.proto.GetGroup() == "" && strings.EqualFold(owned.proto.GetKind(), "Pod") {
			resp.Containers, hasPrev = extractPodContainersAndRestart(trimmed)
		}
		rawYAML, err := yaml.Marshal(obj)
		if err != nil {
			return nil, fmt.Errorf("marshal sanitized yaml: %w", err)
		}
		resp.LiveManifestYaml = strings.TrimSpace(string(rawYAML))
		resp.HasPreviousLogs = hasPrev || owned.proto.GetHasPreviousLogs()
	}

	k8sEvents, evErr := r.argo.listResourceEvents(
		ctx,
		resolved.argoName,
		owned.proto.GetNamespace(),
		owned.proto.GetResourceName(),
		owned.proto.GetUid(),
	)
	if evErr == nil && len(k8sEvents) > 0 {
		type timedEvent struct {
			ts    time.Time
			proto *devopsv1.DeploymentResourceEvent
		}
		matched := make([]timedEvent, 0, len(k8sEvents))
		for i := range k8sEvents {
			ev := &k8sEvents[i]
			ts := ev.LastTimestamp.Time
			if ts.IsZero() && !ev.EventTime.IsZero() {
				ts = ev.EventTime.Time
			}
			if ts.IsZero() {
				ts = ev.CreationTimestamp.Time
			}
			var tsProto *timestamppb.Timestamp
			if !ts.IsZero() {
				tsProto = timestamppb.New(ts)
			}
			count := max(ev.Count, int32(1))
			msg := strings.TrimSpace(ev.Message)
			if lower := strings.ToLower(msg); strings.Contains(lower, "node ") || strings.Contains(lower, "host ") {
				msg = nodeIPPattern.ReplaceAllString(msg, "<redacted-ip>")
			}
			matched = append(matched, timedEvent{
				ts: ts,
				proto: &devopsv1.DeploymentResourceEvent{
					Type:          cmp.Or(strings.TrimSpace(ev.Type), corev1.EventTypeNormal),
					Reason:        ev.Reason,
					Message:       msg,
					Count:         count,
					LastTimestamp: tsProto,
				},
			})
		}
		slices.SortFunc(matched, func(a, b timedEvent) int {
			if !a.ts.Equal(b.ts) {
				if a.ts.After(b.ts) {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.proto.GetReason(), b.proto.GetReason())
		})
		if len(matched) > maxInspectedResourceEvents {
			matched = matched[:maxInspectedResourceEvents]
		}
		resp.Events = make([]*devopsv1.DeploymentResourceEvent, len(matched))
		for i := range matched {
			resp.Events[i] = matched[i].proto
		}
	}
	appendSyncFallback()
	return resp, nil
}

func (r *deploymentRepo) WatchDeploymentLogs(
	ctx context.Context,
	name devopsv1.DeploymentName,
	query biz.DeploymentLogQuery,
	onWait func() error,
	send func(*devopsv1.WatchDeploymentLogsResponse) error,
) error {
	resolved, ownedPod, err := r.resolveOwnedResource(ctx, name, biz.DeploymentResourceKey{
		Group:        "",
		Kind:         "Pod",
		ResourceName: query.PodName,
	})
	if err != nil {
		return err
	}
	if !ownedPod.proto.GetLiveExists() {
		return biz.ErrNotFound
	}

	rawPodManifest, err := r.argo.getResource(ctx, resolved.argoName, argoResourceRef{
		Group:     "",
		Version:   cmp.Or(strings.TrimSpace(ownedPod.proto.GetVersion()), "v1"),
		Kind:      "Pod",
		Namespace: ownedPod.proto.GetNamespace(),
		Name:      ownedPod.proto.GetResourceName(),
	})
	if err != nil {
		return err
	}
	validContainers, _ := extractPodContainersAndRestart(rawPodManifest)
	if len(validContainers) == 0 {
		return biz.ErrNotFound
	}

	containerName := query.ContainerName
	if containerName == "" {
		containerName = validContainers[0]
	} else if !slices.Contains(validContainers, containerName) {
		return biz.InvalidSpecf("container %q not found in pod %q", containerName, query.PodName)
	}

	truncated, err := r.argo.streamPodLogs(
		ctx,
		resolved.argoName,
		ownedPod.proto.GetNamespace(),
		ownedPod.proto.GetResourceName(),
		containerName,
		query.Follow,
		query.Previous,
		query.TailLines,
		onWait,
		func(lines []string, markTruncated bool) error {
			return send(&devopsv1.WatchDeploymentLogsResponse{
				PodName:       ownedPod.proto.GetResourceName(),
				ContainerName: containerName,
				Lines:         lines,
				Truncated:     markTruncated,
			})
		},
	)
	if err != nil {
		return err
	}
	return send(&devopsv1.WatchDeploymentLogsResponse{
		PodName:       ownedPod.proto.GetResourceName(),
		ContainerName: containerName,
		Truncated:     truncated,
		Eof:           true,
	})
}

type resolvedDeploymentTarget struct {
	projectNS string
	app       *devopsv1alpha1.Application
	target    devopsv1alpha1.DeliveryTarget
	env       *devopsv1alpha1.Env
	conn      *devopsv1alpha1.RepoConn
	argoName  string
	argoApp   *argoApplication
}

type assembledResource struct {
	proto       *devopsv1.DeploymentResource
	syncMessage string
}

type assembledTreeResult struct {
	items        []assembledResource
	resources    []*devopsv1.DeploymentResource
	images       []string
	externalURLs []string
	internalURLs []string
}

func (r *deploymentRepo) resolveSingleTarget(
	ctx context.Context,
	name devopsv1.DeploymentName,
) (*resolvedDeploymentTarget, error) {
	projectNS, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}

	var app devopsv1alpha1.Application
	if err := k8scrud.Get(ctx, r.data.client, types.NamespacedName{Namespace: projectNS, Name: name.Application}, &app); err != nil {
		return nil, translateK8sError(err)
	}
	if !app.DeletionTimestamp.IsZero() || app.Spec.Delivery == nil {
		return nil, biz.ErrNotFound
	}

	var matched *devopsv1alpha1.DeliveryTarget
	for i := range app.Spec.Delivery.Targets {
		if app.Spec.Delivery.Targets[i].Env == name.Deployment {
			matched = &app.Spec.Delivery.Targets[i]
			break
		}
	}
	if matched == nil {
		return nil, biz.ErrNotFound
	}

	var envCR *devopsv1alpha1.Env
	var envObj devopsv1alpha1.Env
	if err := r.data.client.Get(ctx, types.NamespacedName{Namespace: projectNS, Name: matched.Env}, &envObj); err == nil {
		envCR = &envObj
	} else if !apierrors.IsNotFound(err) {
		return nil, translateK8sError(err)
	}

	var connCR *devopsv1alpha1.RepoConn
	var connObj devopsv1alpha1.RepoConn
	if err := r.data.client.Get(ctx, types.NamespacedName{Namespace: projectNS, Name: matched.ConnRef}, &connObj); err == nil {
		connCR = &connObj
	} else if !apierrors.IsNotFound(err) {
		return nil, translateK8sError(err)
	}

	argoName := ns.ArgoApplicationName(name.Project, app.Name, matched.Env)
	argoApp, err := r.argo.getApplication(ctx, argoName)
	if err != nil {
		return nil, err
	}
	if argoApp != nil {
		if err := verifyArgoOwnership(projectNS, &app, matched.Env, envCR, argoApp, argoName); err != nil {
			return nil, err
		}
	}

	return &resolvedDeploymentTarget{
		projectNS: projectNS,
		app:       &app,
		target:    *matched,
		env:       envCR,
		conn:      connCR,
		argoName:  argoName,
		argoApp:   argoApp,
	}, nil
}

func (r *deploymentRepo) resolveOwnedResource(
	ctx context.Context,
	name devopsv1.DeploymentName,
	target biz.DeploymentResourceKey,
) (*resolvedDeploymentTarget, *assembledResource, error) {
	resolved, err := r.resolveSingleTarget(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	if resolved.argoApp == nil {
		return nil, nil, biz.ErrNotFound
	}
	tree, err := r.argo.getResourceTree(ctx, resolved.argoName)
	if err != nil {
		return nil, nil, err
	}

	targetNS := ""
	if resolved.env != nil {
		targetNS = resolved.env.Status.TargetNamespace
	}
	if targetNS == "" {
		targetNS, _ = ns.DevOpsCD.Name(name.Project, name.Deployment)
	}

	built := assembleResourcesFromArgoTree(resolved.argoApp, tree, targetNS)
	for i := range built.items {
		p := built.items[i].proto
		if p.GetGroup() == target.Group &&
			strings.EqualFold(p.GetKind(), target.Kind) &&
			p.GetResourceName() == target.ResourceName {
			return resolved, &built.items[i], nil
		}
	}
	return nil, nil, biz.ErrNotFound
}

func verifyArgoOwnership(
	projectNS string,
	app *devopsv1alpha1.Application,
	envName string,
	env *devopsv1alpha1.Env,
	argoApp *argoApplication,
	expectedName string,
) error {
	labels := argoApp.Metadata.Labels
	ann := argoApp.Metadata.Annotations
	if argoApp.Metadata.Name != expectedName ||
		labels[ns.LabelProjectNamespace] != projectNS ||
		labels[ns.LabelApplicationName] != app.Name ||
		labels[ns.LabelEnv] != envName ||
		ann[k8s.AnnotationOwnerUID] != string(app.UID) {
		return biz.ErrConflict
	}
	if env != nil && env.UID != "" && ann[ns.AnnotationEnvUID] != "" && ann[ns.AnnotationEnvUID] != string(env.UID) {
		return biz.ErrConflict
	}
	return nil
}

func (r *deploymentRepo) buildDeploymentSummary(
	ctx context.Context,
	projectID string,
	app *devopsv1alpha1.Application,
	target devopsv1alpha1.DeliveryTarget,
	env *devopsv1alpha1.Env,
	conn *devopsv1alpha1.RepoConn,
	argoName string,
	argoApp *argoApplication,
) *devopsv1.Deployment {
	autoSync := true
	if target.AutoSync != nil {
		autoSync = *target.AutoSync
	}

	dto := &devopsv1.Deployment{
		Name:                   devopsv1.NewDeploymentName(projectID, app.Name, target.Env).MustFormat(),
		ApplicationId:          app.Name,
		ApplicationDisplayName: app.Spec.DisplayName,
		Env:                    target.Env,
		ConnRef:                target.ConnRef,
		TargetRevision:         cmp.Or(strings.TrimSpace(target.TargetRevision), "HEAD"),
		Path:                   target.Path,
		AutoSync:               autoSync,
		SyncState:              devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC,
		HealthState:            devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_MISSING,
	}

	if conn != nil {
		dto.RepoUrl = conn.Spec.RepoURL
	}
	if env != nil {
		dto.EnvDisplayName = env.Spec.DisplayName
		dto.Location = env.Spec.Location
		dto.TargetNamespace = env.Status.TargetNamespace
		for _, cond := range env.Status.Conditions {
			if cond.Type == "ClusterReady" && cond.Status == metav1.ConditionFalse {
				dto.ClusterUnreachable = true
				dto.ClusterMessage = cmp.Or(strings.TrimSpace(cond.Message), "目标集群暂不可达")
			}
		}
	}
	if dto.TargetNamespace == "" {
		if derived, err := ns.DevOpsCD.Name(projectID, target.Env); err == nil {
			dto.TargetNamespace = derived
		}
	}
	if argoApp == nil {
		return dto
	}

	dto.ArgoApplication = argoName
	if r.argoBase != "" {
		dto.ArgoUrl = r.argoBase + "/applications/" + argoName
	}

	dto.SyncState = parseArgoSyncState(argoApp.Status.Sync.Status)
	dto.SyncedRevision = argoApp.Status.Sync.Revision
	dto.HealthState = parseArgoHealthState(argoApp.Status.Health.Status)
	dto.Artifacts = mergeUniqueStrings(nil, argoApp.Status.Summary.Images)
	dto.ExternalUrls = mergeUniqueStrings(nil, argoApp.Status.Summary.ExternalURLs)
	// Argo CD v3.3 summary.externalURLs only inspects Ingress/Route; extract Gateway API HTTPRoute hostnames from cached manifests.
	for _, rs := range argoApp.Status.Resources {
		if rs.Group != "gateway.networking.k8s.io" || rs.Kind != "HTTPRoute" {
			continue
		}
		if rs.Namespace != "" && dto.TargetNamespace != "" && rs.Namespace != dto.TargetNamespace {
			continue
		}
		rawRoute, routeErr := r.argo.getResource(ctx, argoName, argoResourceRef{
			Group:     rs.Group,
			Version:   cmp.Or(strings.TrimSpace(rs.Version), "v1"),
			Kind:      rs.Kind,
			Namespace: cmp.Or(strings.TrimSpace(rs.Namespace), dto.TargetNamespace),
			Name:      rs.Name,
		})
		if routeErr != nil || strings.TrimSpace(rawRoute) == "" {
			continue
		}
		var routeDoc struct {
			Spec struct {
				Hostnames []string `json:"hostnames"`
			} `json:"spec"`
		}
		if json.Unmarshal([]byte(rawRoute), &routeDoc) != nil {
			continue
		}
		var routeURLs []string
		for _, h := range routeDoc.Spec.Hostnames {
			h = strings.TrimSpace(h)
			if h != "" && !strings.HasPrefix(h, "*.") {
				routeURLs = append(routeURLs, "https://"+h)
			}
		}
		dto.ExternalUrls = mergeUniqueStrings(dto.ExternalUrls, routeURLs)
	}

	var latest time.Time
	if op := argoApp.Status.OperationState; op != nil {
		if strings.EqualFold(op.Phase, "Failed") || strings.EqualFold(op.Phase, "Error") {
			dto.SyncState = devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNC_FAILED
			dto.SyncError = strings.TrimSpace(op.Message)
		}
		if t, err := time.Parse(time.RFC3339, op.FinishedAt); err == nil && t.After(latest) {
			latest = t
		}
	}
	for _, h := range argoApp.Status.History {
		if t, err := time.Parse(time.RFC3339, h.DeployedAt); err == nil && t.After(latest) {
			latest = t
		}
	}
	if !latest.IsZero() {
		dto.LastDeployedTime = timestamppb.New(latest)
	}

	for _, cond := range argoApp.Status.Conditions {
		msg := strings.TrimSpace(cond.Message)
		if !strings.HasSuffix(cond.Type, "Error") || msg == "" {
			continue
		}
		lower := strings.ToLower(msg)
		if strings.Contains(lower, "connection refused") ||
			strings.Contains(lower, "i/o timeout") ||
			strings.Contains(lower, "no such host") ||
			strings.Contains(lower, "dial tcp") ||
			strings.Contains(lower, "unreachable") {
			dto.ClusterUnreachable = true
			dto.ClusterMessage = "目标集群暂不可达"
		} else {
			dto.SyncState = devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNC_FAILED
			if dto.SyncError == "" {
				dto.SyncError = msg
			}
		}
	}
	return dto
}

func assembleResourcesFromArgoTree(
	argoApp *argoApplication,
	tree *argoApplicationTree,
	targetNS string,
) assembledTreeResult {
	type resKey struct{ group, kind, name string }
	statusByKey := make(map[resKey]argoResourceStatus)
	syncErrByKey := make(map[resKey]string)

	kindWeight := func(kind string) int {
		switch kind {
		case "Deployment", "StatefulSet", "DaemonSet", "CronJob", "Job":
			return 1
		case "Service", "Ingress", "HTTPRoute":
			return 2
		case "ConfigMap", "Secret", "PersistentVolumeClaim":
			return 3
		case "ReplicaSet":
			return 4
		case "Pod":
			return 5
		default:
			return 6
		}
	}

	for _, rs := range argoApp.Status.Resources {
		if rs.Namespace != "" && targetNS != "" && rs.Namespace != targetNS {
			continue
		}
		statusByKey[resKey{group: rs.Group, kind: rs.Kind, name: rs.Name}] = rs
	}
	if op := argoApp.Status.OperationState; op != nil && op.SyncResult != nil {
		for _, sr := range op.SyncResult.Resources {
			if sr.Status != "SyncFailed" && sr.Status != "PruneSkipped" {
				continue
			}
			if sr.Namespace != "" && targetNS != "" && sr.Namespace != targetNS {
				continue
			}
			k := resKey{group: sr.Group, kind: sr.Kind, name: sr.Name}
			syncErrByKey[k] = sr.Message
			if cur, exists := statusByKey[k]; exists {
				cur.Status = "SyncFailed"
				statusByKey[k] = cur
			} else {
				statusByKey[k] = argoResourceStatus{
					Group:     sr.Group,
					Version:   sr.Version,
					Kind:      sr.Kind,
					Namespace: cmp.Or(strings.TrimSpace(sr.Namespace), targetNS),
					Name:      sr.Name,
					Status:    "SyncFailed",
					Health:    argoHealthStatus{Status: "Missing", Message: sr.Message},
				}
			}
		}
	}

	var out assembledTreeResult
	var nodes []argoResourceNode
	if tree != nil {
		for _, n := range tree.Nodes {
			if n.Namespace != "" && targetNS != "" && n.Namespace != targetNS {
				continue
			}
			nodes = append(nodes, n)
		}
	}

	byUID := make(map[string]*argoResourceNode, len(nodes))
	childrenByParent := make(map[string][]int)
	var roots []int

	for i := range nodes {
		if nodes[i].UID != "" {
			byUID[nodes[i].UID] = &nodes[i]
		}
	}
	for i := range nodes {
		parentUID := ""
		for _, pref := range nodes[i].ParentRefs {
			if pref.UID != "" && byUID[pref.UID] != nil {
				parentUID = pref.UID
				break
			}
		}
		if parentUID == "" {
			roots = append(roots, i)
		} else {
			childrenByParent[parentUID] = append(childrenByParent[parentUID], i)
		}
	}

	sortIdx := func(indices []int) {
		slices.SortFunc(indices, func(a, b int) int {
			if c := cmp.Compare(kindWeight(nodes[a].Kind), kindWeight(nodes[b].Kind)); c != 0 {
				return c
			}
			return cmp.Compare(nodes[a].Name, nodes[b].Name)
		})
	}
	sortIdx(roots)
	for p := range childrenByParent {
		sortIdx(childrenByParent[p])
	}

	seenTopKeys := make(map[resKey]bool)
	visited := make(map[int]bool, len(nodes))

	var walk func(idx int, parentUID string, depth int32)
	walk = func(idx int, parentUID string, depth int32) {
		if visited[idx] {
			return
		}
		visited[idx] = true
		n := &nodes[idx]
		k := resKey{group: n.Group, kind: n.Kind, name: n.Name}
		seenTopKeys[k] = true

		out.images = mergeUniqueStrings(out.images, n.Images)
		if n.NetworkingInfo != nil {
			out.externalURLs = mergeUniqueStrings(out.externalURLs, n.NetworkingInfo.ExternalURLs)
		}
		if n.Group == "" && n.Kind == "Service" && n.Name != "" {
			out.internalURLs = mergeUniqueStrings(out.internalURLs, []string{"http://" + n.Name})
		}

		var syncState devopsv1.DeploymentSyncState
		var syncMsg string
		if rs, ok := statusByKey[k]; ok && depth == 0 {
			syncState = parseArgoSyncState(rs.Status)
			syncMsg = cmp.Or(strings.TrimSpace(syncErrByKey[k]), strings.TrimSpace(rs.Health.Message))
		}

		healthState := devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_UNSPECIFIED
		var healthMsg string
		if n.Health != nil {
			healthState = parseArgoHealthState(n.Health.Status)
			healthMsg = n.Health.Message
		} else if rs, ok := statusByKey[k]; ok {
			healthState = parseArgoHealthState(rs.Health.Status)
			healthMsg = rs.Health.Message
		}
		if healthState == devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_UNSPECIFIED &&
			(n.Kind == "ConfigMap" || n.Kind == "Secret") {
			healthState = devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_HEALTHY
		}

		var parts []string
		var statusReason, containers, restarts string
		var hasPrev bool
		for _, info := range n.Info {
			val := strings.TrimSpace(info.Value)
			if val == "" || strings.EqualFold(info.Name, "Node") {
				continue
			}
			switch info.Name {
			case "Status Reason":
				statusReason = val
			case "Containers":
				containers = val
			case "Restart Count":
				restarts = val
				if cnt, err := strconv.Atoi(val); err == nil && cnt > 0 {
					hasPrev = true
				}
			case "Host":
				parts = append(parts, val)
			default:
				parts = append(parts, info.Name+": "+val)
			}
		}
		if statusReason != "" {
			parts = append([]string{statusReason}, parts...)
		}
		if n.Kind == "Pod" {
			if containers != "" {
				parts = append(parts, "容器 "+containers)
			}
			if restarts != "" {
				parts = append(parts, "重启 "+restarts+" 次")
			}
		}
		if len(n.Images) > 0 && (n.Kind == "ReplicaSet" || n.Kind == "Deployment" || n.Kind == "StatefulSet") {
			shortRef := n.Images[0]
			if idx := strings.Index(shortRef, "@sha256:"); idx >= 0 {
				digest := shortRef[idx+1:]
				if len(digest) > 15 {
					digest = digest[:15]
				}
				shortRef = digest
			} else if slash := strings.LastIndexByte(shortRef, '/'); slash >= 0 && slash+1 < len(shortRef) {
				shortRef = shortRef[slash+1:]
			}
			parts = append(parts, shortRef)
		}
		if msg := cmp.Or(strings.TrimSpace(syncMsg), strings.TrimSpace(healthMsg)); msg != "" && len(parts) == 0 {
			parts = append(parts, msg)
		}

		item := assembledResource{
			proto: &devopsv1.DeploymentResource{
				Group:           n.Group,
				Version:         n.Version,
				Kind:            n.Kind,
				Namespace:       cmp.Or(strings.TrimSpace(n.Namespace), targetNS),
				ResourceName:    n.Name,
				Uid:             n.UID,
				ParentUid:       parentUID,
				Depth:           depth,
				SyncState:       syncState,
				HealthState:     healthState,
				Summary:         strings.Join(parts, " · "),
				HasPreviousLogs: hasPrev,
				LiveExists:      true,
			},
			syncMessage: syncMsg,
		}
		out.items = append(out.items, item)
		out.resources = append(out.resources, item.proto)

		if n.UID != "" {
			for _, childIdx := range childrenByParent[n.UID] {
				walk(childIdx, n.UID, depth+1)
			}
		}
	}

	for _, rootIdx := range roots {
		walk(rootIdx, "", 0)
	}

	var missingKeys []resKey
	for k := range statusByKey {
		if !seenTopKeys[k] {
			missingKeys = append(missingKeys, k)
		}
	}
	slices.SortFunc(missingKeys, func(a, b resKey) int {
		if c := cmp.Compare(kindWeight(a.kind), kindWeight(b.kind)); c != 0 {
			return c
		}
		return cmp.Compare(a.name, b.name)
	})
	for _, k := range missingKeys {
		rs := statusByKey[k]
		msg := cmp.Or(strings.TrimSpace(syncErrByKey[k]), strings.TrimSpace(rs.Health.Message))
		health := parseArgoHealthState(rs.Health.Status)
		if health == devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_UNSPECIFIED {
			health = devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_MISSING
		}
		item := assembledResource{
			proto: &devopsv1.DeploymentResource{
				Group:        rs.Group,
				Version:      rs.Version,
				Kind:         rs.Kind,
				Namespace:    cmp.Or(strings.TrimSpace(rs.Namespace), targetNS),
				ResourceName: rs.Name,
				Depth:        0,
				SyncState:    parseArgoSyncState(rs.Status),
				HealthState:  health,
				Summary:      cmp.Or(msg, "目标集群中尚无该对象"),
				LiveExists:   false,
			},
			syncMessage: msg,
		}
		out.items = append(out.items, item)
		out.resources = append(out.resources, item.proto)
	}

	return out
}

func extractPodContainersAndRestart(rawPodJSON string) (containers []string, hasPrev bool) {
	var pod corev1.Pod
	if err := json.Unmarshal([]byte(rawPodJSON), &pod); err != nil {
		return nil, false
	}
	for _, c := range pod.Spec.Containers {
		if c.Name != "" {
			containers = append(containers, c.Name)
		}
	}
	for _, c := range pod.Spec.InitContainers {
		if c.Name != "" && !slices.Contains(containers, c.Name) {
			containers = append(containers, c.Name)
		}
	}
	for _, cs := range slices.Concat(pod.Status.ContainerStatuses, pod.Status.InitContainerStatuses) {
		if cs.RestartCount > 0 || cs.LastTerminationState.Terminated != nil {
			hasPrev = true
			break
		}
	}
	return containers, hasPrev
}

func parseArgoSyncState(raw string) devopsv1.DeploymentSyncState {
	switch strings.TrimSpace(raw) {
	case "Synced":
		return devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNCED
	case "OutOfSync":
		return devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC
	case "SyncFailed", "Failed", "Error":
		return devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_SYNC_FAILED
	case "Unknown":
		return devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_UNKNOWN
	default:
		return devopsv1.DeploymentSyncState_DEPLOYMENT_SYNC_STATE_UNSPECIFIED
	}
}

func parseArgoHealthState(raw string) devopsv1.DeploymentHealthState {
	switch strings.TrimSpace(raw) {
	case "Healthy":
		return devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_HEALTHY
	case "Progressing":
		return devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_PROGRESSING
	case "Degraded":
		return devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_DEGRADED
	case "Missing":
		return devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_MISSING
	case "Suspended":
		return devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_SUSPENDED
	case "Unknown":
		return devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_UNKNOWN
	default:
		return devopsv1.DeploymentHealthState_DEPLOYMENT_HEALTH_STATE_UNSPECIFIED
	}
}

func mergeUniqueStrings(base, extra []string) []string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range slices.Concat(base, extra) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
