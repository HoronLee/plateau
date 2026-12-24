package data

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"google.golang.org/protobuf/types/known/timestamppb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

var tektonPipelineRunListGVK = schema.GroupVersionKind{
	Group:   "tekton.dev",
	Version: "v1",
	Kind:    "PipelineRunList",
}

type pipelineRunRepo struct {
	data    *Data
	results *TektonResultsClient
	pipeRep biz.PipelineRepo
}

// NewPipelineRunRepo constructs the stateless dual-source PipelineRunRepo merging live K8s CRs and Tekton Results.
func NewPipelineRunRepo(d *Data, results *TektonResultsClient, pipeRep biz.PipelineRepo) (biz.PipelineRunRepo, error) {
	if d == nil {
		return nil, fmt.Errorf("devops pipeline run repo: data is nil")
	}
	if pipeRep == nil {
		return nil, fmt.Errorf("devops pipeline run repo: pipeline repo is nil")
	}
	return &pipelineRunRepo{
		data:    d,
		results: results,
		pipeRep: pipeRep,
	}, nil
}

func (r *pipelineRunRepo) ListPipelineRuns(ctx context.Context, projectID string) (*biz.PipelineRunListOutput, error) {
	ns, err := resolveProjectNamespace(projectID)
	if err != nil {
		return nil, err
	}

	conns, apps, err := r.loadProjectContext(ctx, projectID, ns)
	if err != nil {
		return nil, err
	}

	liveList, err := r.listLivePipelineRuns(ctx, ns)
	if err != nil {
		return nil, err
	}
	archivedList, degraded := r.results.ListPipelineRuns(ctx, ns)

	byUID := make(map[string]*devopsv1.PipelineRun, len(liveList)+len(archivedList))
	for i := range archivedList {
		dto := normalizePipelineRun(projectID, &archivedList[i], devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, conns, apps)
		if dto.GetUid() != "" {
			byUID[dto.GetUid()] = dto
		}
	}
	// Live Kubernetes objects take precedence over archived Tekton Results snapshots for the same UID.
	for i := range liveList {
		dto := normalizePipelineRun(projectID, &liveList[i], devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, conns, apps)
		if dto.GetUid() != "" {
			byUID[dto.GetUid()] = dto
		}
	}

	items := make([]*devopsv1.PipelineRun, 0, len(byUID))
	for _, dto := range byUID {
		items = append(items, dto)
	}
	return &biz.PipelineRunListOutput{
		Items:           items,
		ResultsDegraded: degraded,
	}, nil
}

func (r *pipelineRunRepo) GetPipelineRun(ctx context.Context, name devopsv1.PipelineRunName) (*devopsv1.PipelineRun, error) {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return nil, err
	}

	conns, apps, err := r.loadProjectContext(ctx, name.Project, ns)
	if err != nil {
		return nil, err
	}

	liveList, err := r.listLivePipelineRuns(ctx, ns)
	if err != nil {
		return nil, err
	}
	for i := range liveList {
		if string(liveList[i].GetUID()) == name.PipelineRun {
			return normalizePipelineRun(name.Project, &liveList[i], devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, conns, apps), nil
		}
	}

	archived, err := r.results.GetPipelineRun(ctx, ns, name.PipelineRun)
	if err != nil {
		if errors.Is(err, biz.ErrNotFound) {
			return nil, biz.ErrNotFound
		}
		return nil, err
	}
	return normalizePipelineRun(name.Project, archived, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, conns, apps), nil
}

func (r *pipelineRunRepo) listLivePipelineRuns(ctx context.Context, ns string) ([]unstructured.Unstructured, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(tektonPipelineRunListGVK)
	if err := r.data.client.List(ctx, list, ctrlclient.InNamespace(ns)); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	return list.Items, nil
}

func (r *pipelineRunRepo) loadProjectContext(
	ctx context.Context,
	projectID, ns string,
) ([]devopsv1alpha1.RepoConn, []*devopsv1.Application, error) {
	var connList devopsv1alpha1.RepoConnList
	if err := r.data.client.List(ctx, &connList, ctrlclient.InNamespace(ns)); err != nil && !apierrors.IsNotFound(err) {
		return nil, nil, translateK8sError(err)
	}
	apps, err := r.pipeRep.ListProjectApplications(ctx, projectID)
	if err != nil {
		return nil, nil, err
	}
	return connList.Items, apps, nil
}

func normalizePipelineRun(
	projectID string,
	obj *unstructured.Unstructured,
	source devopsv1.PipelineRunStorageSource,
	conns []devopsv1alpha1.RepoConn,
	apps []*devopsv1.Application,
) *devopsv1.PipelineRun {
	uid := strings.TrimSpace(string(obj.GetUID()))
	k8sName := strings.TrimSpace(obj.GetName())
	labels := obj.GetLabels()
	anns := obj.GetAnnotations()

	pipelineName := firstNonEmpty(
		anns["pipelinesascode.tekton.dev/original-prname"],
		labels["pipelinesascode.tekton.dev/original-prname"],
		labels["tekton.dev/pipeline"],
		stripRandomGenerateSuffix(k8sName),
	)
	pipelineFile := firstNonEmpty(
		anns["pipelinesascode.tekton.dev/source-file"],
		anns["pipelinesascode.tekton.dev/pipeline-file"],
	)

	repoConnID := matchRepoConnID(conns, labels, anns)
	explicitAppLabel := firstNonEmpty(
		labels["delivery.tekton.dev/application"],
		labels["devops.plateau.dev/application"],
		anns["delivery.tekton.dev/application"],
		anns["devops.plateau.dev/application"],
	)
	pathChanges := splitPaCPathAnnotation(anns["pipelinesascode.tekton.dev/on-path-change"])
	matchedApps, _ := biz.MatchApplicationsForRepo(apps, repoConnID, explicitAppLabel, pathChanges)
	primaryApp := ""
	if len(matchedApps) > 0 {
		primaryApp = matchedApps[0]
	}

	createTime := obj.GetCreationTimestamp().Time
	startTime := parseUnstructuredRFC3339(obj.Object, "status", "startTime")
	completeTime := parseUnstructuredRFC3339(obj.Object, "status", "completionTime")
	state, statusReason, statusMsg := classifyPipelineRunState(obj.Object, !startTime.IsZero())

	var durationMs int64
	if !startTime.IsZero() {
		end := completeTime
		if end.IsZero() && (state == devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING || state == devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED) {
			end = time.Now().UTC()
		}
		if !end.IsZero() && !end.Before(startTime) {
			durationMs = end.Sub(startTime).Milliseconds()
		}
	}

	eventType := firstNonEmpty(
		anns["pipelinesascode.tekton.dev/event-type"],
		labels["pipelinesascode.tekton.dev/event-type"],
	)
	targetBranch := strings.TrimPrefix(firstNonEmpty(
		anns["pipelinesascode.tekton.dev/branch"],
		labels["pipelinesascode.tekton.dev/branch"],
		anns["pipelinesascode.tekton.dev/source-branch"],
	), "refs/heads/")
	commitSHA := firstNonEmpty(
		anns["pipelinesascode.tekton.dev/sha"],
		labels["pipelinesascode.tekton.dev/sha"],
	)
	commitTitle := strings.TrimSpace(anns["pipelinesascode.tekton.dev/sha-title"])
	commitURL := strings.TrimSpace(anns["pipelinesascode.tekton.dev/sha-url"])
	prNumber := firstNonEmpty(
		anns["pipelinesascode.tekton.dev/pull-request"],
		labels["pipelinesascode.tekton.dev/pull-request"],
	)
	prURL := strings.TrimSpace(anns["pipelinesascode.tekton.dev/pull-request-url"])
	actor := firstNonEmpty(
		anns["pipelinesascode.tekton.dev/sender"],
		labels["pipelinesascode.tekton.dev/sender"],
	)

	dto := &devopsv1.PipelineRun{
		Uid:                   uid,
		K8SName:               k8sName,
		PipelineName:          pipelineName,
		PipelineFile:          pipelineFile,
		RepoConnId:            repoConnID,
		ApplicationId:         primaryApp,
		MatchedApplicationIds: matchedApps,
		State:                 state,
		StatusReason:          statusReason,
		StatusMessage:         statusMsg,
		StorageSource:         source,
		EventType:             eventType,
		TargetBranch:          targetBranch,
		CommitSha:             commitSHA,
		CommitTitle:           commitTitle,
		CommitUrl:             commitURL,
		PullRequestNumber:     prNumber,
		PullRequestUrl:        prURL,
		Actor:                 actor,
		DurationMs:            durationMs,
	}
	if uid != "" {
		dto.Name = devopsv1.NewPipelineRunName(projectID, uid).MustFormat()
	}
	if !createTime.IsZero() {
		dto.CreateTime = timestamppb.New(createTime)
	}
	if !startTime.IsZero() {
		dto.StartTime = timestamppb.New(startTime)
	}
	if !completeTime.IsZero() {
		dto.CompleteTime = timestamppb.New(completeTime)
	}
	return dto
}

func classifyPipelineRunState(raw map[string]any, hasStartTime bool) (devopsv1.PipelineRunState, string, string) {
	conds, found, _ := unstructured.NestedSlice(raw, "status", "conditions")
	if !found || len(conds) == 0 {
		if hasStartTime {
			return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING, "Running", ""
		}
		return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED, "Queued", ""
	}
	for _, entry := range conds {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		condType, _ := m["type"].(string)
		if condType != "Succeeded" {
			continue
		}
		status, _ := m["status"].(string)
		reason, _ := m["reason"].(string)
		msg, _ := m["message"].(string)
		lowerReason := strings.ToLower(reason)

		switch status {
		case "True":
			return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, reason, msg
		case "False":
			switch {
			case strings.Contains(lowerReason, "cancel"):
				return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_CANCELLED, reason, msg
			case strings.Contains(lowerReason, "timeout") || strings.Contains(lowerReason, "timedout"):
				return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_TIMED_OUT, reason, msg
			default:
				return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_FAILED, reason, msg
			}
		default:
			if !hasStartTime || strings.Contains(lowerReason, "pending") || strings.Contains(lowerReason, "queued") {
				return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED, reason, msg
			}
			return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING, reason, msg
		}
	}
	if hasStartTime {
		return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING, "Running", ""
	}
	return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED, "Queued", ""
}

func matchRepoConnID(conns []devopsv1alpha1.RepoConn, labels, anns map[string]string) string {
	pacRepo := firstNonEmpty(
		labels["pipelinesascode.tekton.dev/repository"],
		anns["pipelinesascode.tekton.dev/repository"],
	)
	if pacRepo != "" {
		for i := range conns {
			if conns[i].Name == pacRepo || conns[i].Status.PaCRepoName == pacRepo {
				return conns[i].Name
			}
		}
	}

	repoURL := strings.TrimSpace(anns["pipelinesascode.tekton.dev/repo-url"])
	if repoURL != "" {
		norm := strings.ToLower(stripGitSuffixURL(repoURL))
		for i := range conns {
			if strings.ToLower(stripGitSuffixURL(conns[i].Spec.RepoURL)) == norm {
				return conns[i].Name
			}
		}
	}

	org := strings.TrimSpace(labels["pipelinesascode.tekton.dev/url-org"])
	repo := strings.TrimSpace(labels["pipelinesascode.tekton.dev/url-repository"])
	if org != "" && repo != "" {
		wantPath := strings.ToLower("/" + org + "/" + repo)
		for i := range conns {
			if parsed, err := url.Parse(conns[i].Spec.RepoURL); err == nil {
				if strings.ToLower(stripGitSuffixURL(parsed.Path)) == wantPath {
					return conns[i].Name
				}
			}
		}
	}
	return pacRepo
}

func parseUnstructuredRFC3339(obj map[string]any, fields ...string) time.Time {
	raw, found, _ := unstructured.NestedString(obj, fields...)
	if !found || strings.TrimSpace(raw) == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}
	}
	return t
}

func stripRandomGenerateSuffix(name string) string {
	idx := strings.LastIndex(name, "-")
	if idx <= 0 || len(name)-idx-1 != 5 {
		return name
	}
	return name[:idx]
}

func splitPaCPathAnnotation(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	var out []string
	for _, part := range strings.Split(trimmed, ",") {
		v := strings.Trim(strings.TrimSpace(part), `"'`)
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
