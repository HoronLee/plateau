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
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"knative.dev/pkg/apis"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

const maxArchivedArtifactFallbackRuns = 20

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
	ciNS, err := r.data.ciNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return &biz.PipelineRunListOutput{}, nil
	}
	if err != nil {
		return nil, err
	}

	conns, apps, err := r.loadProjectContext(ctx, projectID)
	if err != nil {
		return nil, err
	}

	liveList, err := r.listLivePipelineRuns(ctx, ciNS)
	if err != nil {
		return nil, err
	}
	archivedList, degraded := r.results.ListPipelineRuns(ctx, ciNS)

	byUID := make(map[string]*devopsv1.PipelineRun, len(liveList)+len(archivedList))
	prByUID := make(map[string]*tektonv1.PipelineRun, len(liveList)+len(archivedList))
	for i := range archivedList {
		dto := normalizePipelineRun(projectID, &archivedList[i], devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, conns, apps)
		if dto.GetUid() != "" {
			byUID[dto.GetUid()] = dto
			prByUID[dto.GetUid()] = &archivedList[i]
		}
	}
	// Live Kubernetes objects take precedence over archived Tekton Results snapshots for the same UID.
	for i := range liveList {
		dto := normalizePipelineRun(projectID, &liveList[i], devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, conns, apps)
		if dto.GetUid() != "" {
			byUID[dto.GetUid()] = dto
			prByUID[dto.GetUid()] = &liveList[i]
		}
	}

	r.enrichListArtifactsFromTaskRuns(ctx, ciNS, byUID, prByUID)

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
	ciNS, err := r.data.ciNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}

	conns, apps, err := r.loadProjectContext(ctx, name.Project)
	if err != nil {
		return nil, err
	}

	pr, source, err := r.resolvePipelineRunObject(ctx, ciNS, name.PipelineRun)
	if err != nil {
		return nil, err
	}
	dto := normalizePipelineRun(name.Project, pr, source, conns, apps)
	if err := r.attachPipelineRunDetail(ctx, ciNS, pr, source, dto); err != nil {
		return nil, err
	}
	return dto, nil
}

func (r *pipelineRunRepo) resolvePipelineRunObject(
	ctx context.Context,
	ns, id string,
) (*tektonv1.PipelineRun, devopsv1.PipelineRunStorageSource, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_UNSPECIFIED, biz.ErrNotFound
	}

	liveList, err := r.listLivePipelineRuns(ctx, ns)
	if err != nil {
		return nil, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_UNSPECIFIED, err
	}
	var liveByName *tektonv1.PipelineRun
	for i := range liveList {
		if string(liveList[i].UID) == id {
			found := liveList[i]
			return &found, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, nil
		}
		if liveList[i].Name == id {
			if liveByName == nil || liveList[i].CreationTimestamp.After(liveByName.CreationTimestamp.Time) {
				candidate := liveList[i]
				liveByName = &candidate
			}
		}
	}
	if liveByName != nil {
		return liveByName, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, nil
	}

	archived, err := r.results.GetPipelineRun(ctx, ns, id)
	if err != nil {
		if errors.Is(err, biz.ErrNotFound) {
			return nil, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_UNSPECIFIED, biz.ErrNotFound
		}
		return nil, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_UNSPECIFIED, err
	}
	return archived, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, nil
}

func (r *pipelineRunRepo) listLivePipelineRuns(ctx context.Context, ns string) ([]tektonv1.PipelineRun, error) {
	var list tektonv1.PipelineRunList
	if err := r.data.client.List(ctx, &list, ctrlclient.InNamespace(ns)); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	return list.Items, nil
}

func (r *pipelineRunRepo) loadProjectContext(
	ctx context.Context,
	projectID string,
) ([]devopsv1alpha1.RepoConn, []*devopsv1.Application, error) {
	managementNS, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		// Runs can outlive their management resources.
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var connList devopsv1alpha1.RepoConnList
	if err := r.data.client.List(ctx, &connList, ctrlclient.InNamespace(managementNS)); err != nil && !apierrors.IsNotFound(err) {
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
	pr *tektonv1.PipelineRun,
	source devopsv1.PipelineRunStorageSource,
	conns []devopsv1alpha1.RepoConn,
	apps []*devopsv1.Application,
) *devopsv1.PipelineRun {
	uid := strings.TrimSpace(string(pr.UID))
	k8sName := strings.TrimSpace(pr.Name)
	labels := pr.Labels
	anns := pr.Annotations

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

	var startTime, completeTime time.Time
	if pr.Status.StartTime != nil {
		startTime = pr.Status.StartTime.Time
	}
	if pr.Status.CompletionTime != nil {
		completeTime = pr.Status.CompletionTime.Time
	}
	state, statusReason, statusMsg := classifyPipelineRunState(pr.Status.GetCondition(apis.ConditionSucceeded), !startTime.IsZero())

	dto := &devopsv1.PipelineRun{
		Uid:                   uid,
		K8SName:               k8sName,
		PipelineName:          pipelineName,
		PipelineFile:          pipelineFile,
		RepoConnId:            repoConnID,
		ApplicationId:         primaryApp,
		MatchedApplicationIds: matchedApps,
		State:                 state,
		StatusReason:          sanitizeDevOpsMessage(statusReason, pr.Namespace, ""),
		StatusMessage:         sanitizeDevOpsMessage(statusMsg, pr.Namespace, ""),
		StorageSource:         source,
		EventType:             firstNonEmpty(anns["pipelinesascode.tekton.dev/event-type"], labels["pipelinesascode.tekton.dev/event-type"]),
		TargetBranch:          strings.TrimPrefix(firstNonEmpty(anns["pipelinesascode.tekton.dev/branch"], labels["pipelinesascode.tekton.dev/branch"], anns["pipelinesascode.tekton.dev/source-branch"]), "refs/heads/"),
		CommitSha:             firstNonEmpty(anns["pipelinesascode.tekton.dev/sha"], labels["pipelinesascode.tekton.dev/sha"]),
		CommitTitle:           strings.TrimSpace(anns["pipelinesascode.tekton.dev/sha-title"]),
		CommitUrl:             strings.TrimSpace(anns["pipelinesascode.tekton.dev/sha-url"]),
		PullRequestNumber:     firstNonEmpty(anns["pipelinesascode.tekton.dev/pull-request"], labels["pipelinesascode.tekton.dev/pull-request"]),
		PullRequestUrl:        strings.TrimSpace(anns["pipelinesascode.tekton.dev/pull-request-url"]),
		Actor:                 firstNonEmpty(anns["pipelinesascode.tekton.dev/sender"], labels["pipelinesascode.tekton.dev/sender"]),
		DurationMs:            computeDurationMs(startTime, completeTime, isPipelineRunStateActive(state)),
	}
	if uid != "" {
		dto.Name = devopsv1.NewPipelineRunName(projectID, uid).MustFormat()
	}
	if !pr.CreationTimestamp.IsZero() {
		dto.CreateTime = timestamppb.New(pr.CreationTimestamp.Time)
	}
	if !startTime.IsZero() {
		dto.StartTime = timestamppb.New(startTime)
	}
	if !completeTime.IsZero() {
		dto.CompleteTime = timestamppb.New(completeTime)
	}
	if state == devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED {
		dto.ImageUrl, dto.ImageDigest = extractPipelineRunArtifact(pr)
	}
	return dto
}

func (r *pipelineRunRepo) enrichListArtifactsFromTaskRuns(
	ctx context.Context,
	ns string,
	byUID map[string]*devopsv1.PipelineRun,
	prByUID map[string]*tektonv1.PipelineRun,
) {
	var needLive []string
	var needArchived []string
	for uid, dto := range byUID {
		if dto.GetState() != devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED || dto.GetImageDigest() != "" {
			continue
		}
		switch dto.GetStorageSource() {
		case devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE:
			needLive = append(needLive, uid)
		case devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED:
			needArchived = append(needArchived, uid)
		}
	}

	if len(needLive) > 0 {
		var trList tektonv1.TaskRunList
		if err := r.data.client.List(ctx, &trList, ctrlclient.InNamespace(ns)); err == nil {
			for _, uid := range needLive {
				pr := prByUID[uid]
				matched := filterMatchingTaskRuns(pr, trList.Items)
				imgURL, imgDigest := extractTaskRunsArtifact(matched)
				if imgDigest != "" {
					byUID[uid].ImageUrl = imgURL
					byUID[uid].ImageDigest = imgDigest
				}
			}
		} else if !apierrors.IsNotFound(err) && !meta.IsNoMatchError(err) {
			r.data.log.Warn("list live taskruns for artifact fallback failed", "namespace", ns, "error", err)
		}
	}

	if len(needArchived) > 0 {
		slices.SortFunc(needArchived, func(a, b string) int {
			da, db := byUID[a], byUID[b]
			var ta, tb time.Time
			if da.GetCompleteTime() != nil {
				ta = da.GetCompleteTime().AsTime()
			} else if da.GetCreateTime() != nil {
				ta = da.GetCreateTime().AsTime()
			}
			if db.GetCompleteTime() != nil {
				tb = db.GetCompleteTime().AsTime()
			} else if db.GetCreateTime() != nil {
				tb = db.GetCreateTime().AsTime()
			}
			if !ta.Equal(tb) {
				if ta.After(tb) {
					return -1
				}
				return 1
			}
			return strings.Compare(b, a)
		})
		if len(needArchived) > maxArchivedArtifactFallbackRuns {
			needArchived = needArchived[:maxArchivedArtifactFallbackRuns]
		}
		for _, uid := range needArchived {
			pr := prByUID[uid]
			records, err := r.results.recordsForRun(ctx, ns, pr)
			if err != nil {
				continue
			}
			var imgURL, imgDigest string
			if records.PipelineRun != nil {
				imgURL, imgDigest = extractPipelineRunArtifact(records.PipelineRun)
			}
			if imgDigest == "" {
				matched := filterMatchingTaskRuns(pr, records.TaskRuns)
				imgURL, imgDigest = extractTaskRunsArtifact(matched)
			}
			if imgDigest != "" {
				byUID[uid].ImageUrl = imgURL
				byUID[uid].ImageDigest = imgDigest
			}
		}
	}
}

func extractPipelineRunArtifact(pr *tektonv1.PipelineRun) (string, string) {
	if pr == nil || len(pr.Status.Results) == 0 {
		return "", ""
	}
	var rawURL, rawDigest string
	for _, res := range pr.Status.Results {
		switch strings.ToUpper(strings.TrimSpace(res.Name)) {
		case "IMAGE_URL":
			rawURL = strings.TrimSpace(res.Value.StringVal)
		case "IMAGE_DIGEST":
			rawDigest = strings.TrimSpace(res.Value.StringVal)
		}
	}
	return normalizeExtractedArtifact(rawURL, rawDigest)
}

func extractTaskRunsArtifact(taskRuns []tektonv1.TaskRun) (string, string) {
	var bestURL, bestDigest string
	var bestTime time.Time
	var bestName string

	for i := range taskRuns {
		tr := &taskRuns[i]
		cond := tr.Status.GetCondition(apis.ConditionSucceeded)
		if cond == nil || !cond.IsTrue() {
			continue
		}
		var rawURL, rawDigest string
		for _, res := range tr.Status.Results {
			switch strings.ToUpper(strings.TrimSpace(res.Name)) {
			case "IMAGE_URL":
				rawURL = strings.TrimSpace(res.Value.StringVal)
			case "IMAGE_DIGEST":
				rawDigest = strings.TrimSpace(res.Value.StringVal)
			}
		}
		imgURL, imgDigest := normalizeExtractedArtifact(rawURL, rawDigest)
		if imgDigest == "" {
			continue
		}
		var finish time.Time
		if tr.Status.CompletionTime != nil {
			finish = tr.Status.CompletionTime.Time
		} else {
			finish = tr.CreationTimestamp.Time
		}
		if bestDigest == "" || finish.After(bestTime) || (finish.Equal(bestTime) && tr.Name > bestName) {
			bestURL, bestDigest = imgURL, imgDigest
			bestTime, bestName = finish, tr.Name
		}
	}
	return bestURL, bestDigest
}

func normalizeExtractedArtifact(rawURL, rawDigest string) (string, string) {
	rawURL = strings.TrimSpace(rawURL)
	if biz.IsBuildCacheRepoPath(rawURL) {
		return "", ""
	}
	digest, ok := biz.ValidateOCIDigest(rawDigest)
	if !ok && rawURL != "" {
		_, _, urlDigest := biz.ParseImageReference(rawURL)
		digest, ok = biz.ValidateOCIDigest(urlDigest)
	}
	if !ok {
		return "", ""
	}
	return rawURL, digest
}

func classifyPipelineRunState(cond *apis.Condition, hasStartTime bool) (devopsv1.PipelineRunState, string, string) {
	if cond == nil {
		if hasStartTime {
			return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING, "Running", ""
		}
		return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED, "Queued", ""
	}
	lowerReason := strings.ToLower(cond.Reason)
	switch {
	case cond.IsTrue():
		return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, cond.Reason, cond.Message
	case cond.IsFalse():
		switch {
		case strings.Contains(lowerReason, "cancel"):
			return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_CANCELLED, cond.Reason, cond.Message
		case strings.Contains(lowerReason, "timeout") || strings.Contains(lowerReason, "timedout"):
			return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_TIMED_OUT, cond.Reason, cond.Message
		default:
			return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_FAILED, cond.Reason, cond.Message
		}
	case !hasStartTime || strings.Contains(lowerReason, "pending") || strings.Contains(lowerReason, "queued"):
		return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED, cond.Reason, cond.Message
	default:
		return devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING, cond.Reason, cond.Message
	}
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

	if repoURL := strings.TrimSpace(anns["pipelinesascode.tekton.dev/repo-url"]); repoURL != "" {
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

func computeDurationMs(start, finish time.Time, active bool) int64 {
	if start.IsZero() {
		return 0
	}
	end := finish
	if end.IsZero() && active {
		end = time.Now().UTC()
	}
	if end.IsZero() || end.Before(start) {
		return 0
	}
	return end.Sub(start).Milliseconds()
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
