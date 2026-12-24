package biz

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"
)

const (
	labelDeliveryApplication = "delivery.tekton.dev/application"
	labelDevOpsApplication   = "devops.plateau.dev/application"

	pacAnnotationOnEvent         = "pipelinesascode.tekton.dev/on-event"
	pacAnnotationOnTargetBranch  = "pipelinesascode.tekton.dev/on-target-branch"
	pacAnnotationOnPathChange    = "pipelinesascode.tekton.dev/on-path-change"
	pacAnnotationOnPathChangeIgn = "pipelinesascode.tekton.dev/on-path-change-ignore"
	pacAnnotationOnCELExpression = "pipelinesascode.tekton.dev/on-cel-expression"
	pacAnnotationOnComment       = "pipelinesascode.tekton.dev/on-comment"
)

// RepoConnContext bundles a projected RepoConn with its internal decrypted GitEndpoint.
type RepoConnContext struct {
	ConnID   string
	Conn     *devopsv1.RepoConn
	Endpoint GitEndpoint
}

// PipelineRepo provides read-only project state for .tekton/ discovery and starter templates.
type PipelineRepo interface {
	GetRepoConnContext(ctx context.Context, name devopsv1.RepoConnName) (*RepoConnContext, error)
	ListProjectRepoConnContexts(ctx context.Context, projectID string) ([]RepoConnContext, error)
	GetApplication(ctx context.Context, name devopsv1.ApplicationName) (*devopsv1.Application, error)
	ListProjectApplications(ctx context.Context, projectID string) ([]*devopsv1.Application, error)
}

// ListPipelinesOutput carries all matched pipelines and scanned repo reference summaries before pagination.
type ListPipelinesOutput struct {
	Pipelines []*devopsv1.Pipeline
	RepoRefs  []*devopsv1.RepoRefSummary
}

// PipelineUsecase coordinates .tekton/ pipeline discovery and starter rendering.
type PipelineUsecase struct {
	repo PipelineRepo
	git  GitProvider
	cfg  *conf.Devops
}

// NewPipelineUsecase constructs PipelineUsecase.
func NewPipelineUsecase(repo PipelineRepo, git GitProvider, cfg *conf.Devops) (*PipelineUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("devops pipeline usecase: repo is nil")
	}
	if git == nil {
		return nil, fmt.Errorf("devops pipeline usecase: git provider is nil")
	}
	normCfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &PipelineUsecase{repo: repo, git: git, cfg: normCfg}, nil
}

// ListPipelines scans one RepoConn or all project RepoConns ("-") for .tekton/*.{yaml,yml} files.
func (uc *PipelineUsecase) ListPipelines(
	ctx context.Context,
	parent devopsv1.RepoConnName,
	applicationID, ref string,
	includeRawYAML bool,
) (*ListPipelinesOutput, error) {
	apps, err := uc.repo.ListProjectApplications(ctx, parent.Project)
	if err != nil {
		return nil, err
	}

	appID := strings.TrimSpace(applicationID)
	var filterApp *devopsv1.Application
	if appID != "" {
		filterApp = findProjectApplication(apps, appID)
		if filterApp == nil {
			return nil, fmt.Errorf("%w: %q", ErrApplicationNotFound, appID)
		}
		if filterApp.GetSource().GetConnRef() == "" {
			return &ListPipelinesOutput{}, nil
		}
	}

	var contexts []RepoConnContext
	if parent.RepoConn == "-" {
		if filterApp != nil {
			connRef := filterApp.GetSource().GetConnRef()
			rcCtx, getErr := uc.repo.GetRepoConnContext(ctx, devopsv1.NewRepoConnName(parent.Project, connRef))
			if getErr != nil {
				if errors.Is(getErr, ErrNotFound) {
					return nil, fmt.Errorf("%w: %q", ErrConnNotFound, connRef)
				}
				return nil, getErr
			}
			contexts = []RepoConnContext{*rcCtx}
		} else {
			contexts, err = uc.repo.ListProjectRepoConnContexts(ctx, parent.Project)
			if err != nil {
				return nil, err
			}
		}
	} else {
		if filterApp != nil && filterApp.GetSource().GetConnRef() != parent.RepoConn {
			return &ListPipelinesOutput{}, nil
		}
		rcCtx, getErr := uc.repo.GetRepoConnContext(ctx, parent)
		if getErr != nil {
			if errors.Is(getErr, ErrNotFound) {
				return nil, fmt.Errorf("%w: %q", ErrConnNotFound, parent.RepoConn)
			}
			return nil, getErr
		}
		contexts = []RepoConnContext{*rcCtx}
	}

	singleRepoMode := parent.RepoConn != "-" && appID == ""
	out := &ListPipelinesOutput{
		RepoRefs: make([]*devopsv1.RepoRefSummary, 0, len(contexts)),
	}

	for _, rcCtx := range contexts {
		snap, readErr := uc.git.ReadTektonFiles(ctx, rcCtx.Endpoint, ref)
		if readErr != nil {
			if singleRepoMode {
				return nil, readErr
			}
			// Do not expose internal provider URLs or raw HTTP errors in the per-repo summary.
			message := "无法读取流水线定义，请稍后重试。"
			switch {
			case errors.Is(readErr, ErrGitAuthFailed):
				message = "访问令牌无效或权限不足，请检查仓库连接。"
			case errors.Is(readErr, ErrNotFound):
				message = "仓库不存在或当前凭据无权访问。"
			}
			out.RepoRefs = append(out.RepoRefs, &devopsv1.RepoRefSummary{
				RepoConnId:       rcCtx.ConnID,
				TektonDirState:   devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_UNREACHABLE,
				TektonDirMessage: message,
			})
			continue
		}

		out.RepoRefs = append(out.RepoRefs, &devopsv1.RepoRefSummary{
			RepoConnId:       rcCtx.ConnID,
			ResolvedRef:      snap.ResolvedRef,
			DefaultBranch:    snap.DefaultBranch,
			TektonDirState:   snap.DirState,
			TektonDirMessage: snap.DirMessage,
		})

		for _, rawFile := range snap.Files {
			dto := buildPipelineDTO(parent.Project, rcCtx, snap, rawFile, apps, includeRawYAML)
			if appID != "" && !slices.Contains(dto.GetMatchedApplicationIds(), appID) {
				continue
			}
			out.Pipelines = append(out.Pipelines, dto)
		}
	}

	return out, nil
}

// GetPipeline fetches one .tekton/ pipeline file with full raw YAML.
func (uc *PipelineUsecase) GetPipeline(
	ctx context.Context,
	name devopsv1.PipelineName,
	ref string,
) (*devopsv1.Pipeline, error) {
	rcCtx, err := uc.repo.GetRepoConnContext(ctx, name.RepoConnName())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %q", ErrConnNotFound, name.RepoConn)
		}
		return nil, err
	}
	apps, err := uc.repo.ListProjectApplications(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	snap, rawFile, err := uc.git.ReadTektonFile(ctx, rcCtx.Endpoint, name.Pipeline, ref)
	if err != nil {
		return nil, err
	}
	return buildPipelineDTO(name.Project, *rcCtx, snap, *rawFile, apps, true), nil
}

// GetStarterPipeline renders a ready-to-commit .tekton/ YAML example using real application metadata.
func (uc *PipelineUsecase) GetStarterPipeline(
	ctx context.Context,
	appName devopsv1.ApplicationName,
	preset devopsv1.StarterPipelinePreset,
) (*devopsv1.StarterPipeline, error) {
	app, err := uc.repo.GetApplication(ctx, appName)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %q", ErrApplicationNotFound, appName.Application)
		}
		return nil, err
	}
	connRef := strings.TrimSpace(app.GetSource().GetConnRef())
	if connRef == "" {
		return nil, InvalidSpecf("application %q has no source repository configured", appName.Application)
	}
	rcCtx, err := uc.repo.GetRepoConnContext(ctx, devopsv1.NewRepoConnName(appName.Project, connRef))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %q", ErrConnNotFound, connRef)
		}
		return nil, err
	}

	defaultBranch := "main"
	if snap, readErr := uc.git.ReadTektonFiles(ctx, rcCtx.Endpoint, ""); readErr == nil && strings.TrimSpace(snap.DefaultBranch) != "" {
		defaultBranch = strings.TrimSpace(snap.DefaultBranch)
	}

	return RenderStarterPipeline(uc.cfg, appName.Project, appName.Application, app, rcCtx.Conn, defaultBranch, preset), nil
}

// ParsedTektonPipeline holds metadata extracted from one .tekton/*.{yaml,yml} document.
type ParsedTektonPipeline struct {
	PipelineName     string
	ExplicitAppLabel string
	Trigger          *devopsv1.PipelineTrigger
	ParseError       string
}

type tektonYAMLDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name         string            `yaml:"name"`
		GenerateName string            `yaml:"generateName"`
		Labels       map[string]string `yaml:"labels"`
		Annotations  map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
}

// ParseTektonPipelineYAML parses single- or multi-document Tekton PaC YAML files without failing on syntax errors.
func ParseTektonPipelineYAML(fileName, rawYAML string) ParsedTektonPipeline {
	fallbackName := strings.TrimSuffix(strings.TrimSuffix(fileName, ".yaml"), ".yml")
	result := ParsedTektonPipeline{
		PipelineName: fallbackName,
		Trigger:      &devopsv1.PipelineTrigger{},
	}

	if strings.TrimSpace(rawYAML) == "" {
		result.ParseError = "YAML 文件内容为空"
		return result
	}

	dec := yaml.NewDecoder(strings.NewReader(rawYAML))
	var firstDoc *tektonYAMLDoc
	var pipelineRunDoc *tektonYAMLDoc

	for {
		var doc tektonYAMLDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			result.ParseError = fmt.Sprintf("YAML 语法解析失败: %v", err)
			if pipelineRunDoc == nil {
				return result
			}
			break
		}
		// Keep the first PipelineRun's metadata, but validate the entire YAML stream.
		if pipelineRunDoc != nil {
			continue
		}
		if doc.Kind == "" && doc.APIVersion == "" && doc.Metadata.Name == "" && len(doc.Metadata.Annotations) == 0 {
			continue
		}
		if firstDoc == nil {
			firstDoc = &doc
		}
		if strings.EqualFold(strings.TrimSpace(doc.Kind), "PipelineRun") {
			pipelineRunDoc = &doc
		}
	}

	selected := pipelineRunDoc
	if selected == nil {
		selected = firstDoc
	}
	if selected == nil {
		result.ParseError = "未在文件中找到有效的 Kubernetes / Tekton 资源定义"
		return result
	}

	if n := strings.TrimSpace(selected.Metadata.Name); n != "" {
		result.PipelineName = n
	} else if gn := strings.TrimRight(strings.TrimSpace(selected.Metadata.GenerateName), "-"); gn != "" {
		result.PipelineName = gn
	}

	if v := strings.TrimSpace(selected.Metadata.Labels[labelDeliveryApplication]); v != "" {
		result.ExplicitAppLabel = v
	} else if v := strings.TrimSpace(selected.Metadata.Labels[labelDevOpsApplication]); v != "" {
		result.ExplicitAppLabel = v
	}

	ann := selected.Metadata.Annotations
	result.Trigger = &devopsv1.PipelineTrigger{
		Events:            parsePaCStringList(ann[pacAnnotationOnEvent]),
		TargetBranches:    parsePaCStringList(ann[pacAnnotationOnTargetBranch]),
		PathChanges:       parsePaCStringList(ann[pacAnnotationOnPathChange]),
		PathChangeIgnores: parsePaCStringList(ann[pacAnnotationOnPathChangeIgn]),
		CelExpression:     strings.TrimSpace(ann[pacAnnotationOnCELExpression]),
		Comment:           strings.TrimSpace(ann[pacAnnotationOnComment]),
	}
	return result
}

func parsePaCStringList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []string
		if err := yaml.Unmarshal([]byte(trimmed), &list); err == nil {
			return normalizeNonEmptyStrings(list)
		}
	}
	if strings.Contains(trimmed, ",") {
		return normalizeNonEmptyStrings(strings.Split(trimmed, ","))
	}
	return []string{trimmed}
}

func normalizeNonEmptyStrings(in []string) []string {
	var out []string
	for _, s := range in {
		v := strings.TrimSpace(s)
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// MatchApplicationsForRepo maps a pipeline or PipelineRun to project Applications using
// explicit labels first and context_dir vs on-path-change intersection for Monorepo connections.
func MatchApplicationsForRepo(
	apps []*devopsv1.Application,
	repoConnID string,
	explicitAppLabel string,
	pathChanges []string,
) (matchedAppIDs []string, sharedAcrossRepo bool) {
	type appEntry struct {
		id         string
		contextDir string
	}

	var repoEntries []appEntry
	label := strings.TrimSpace(explicitAppLabel)
	for _, app := range apps {
		conn := strings.TrimSpace(app.GetSource().GetConnRef())
		if conn == "" {
			continue
		}
		parsed, err := devopsv1.ParseApplicationName(app.GetName())
		if err != nil {
			continue
		}
		if label != "" && parsed.Application == label {
			return []string{label}, false
		}
		if conn == repoConnID {
			repoEntries = append(repoEntries, appEntry{
				id:         parsed.Application,
				contextDir: normalizeContextDir(app.GetSource().GetContextDir()),
			})
		}
	}

	slices.SortFunc(repoEntries, func(a, b appEntry) int {
		return strings.Compare(a.id, b.id)
	})

	if len(repoEntries) == 0 {
		return nil, false
	}

	if len(repoEntries) == 1 {
		return []string{repoEntries[0].id}, false
	}

	// Multiple applications share one RepoConn (Monorepo).
	if len(pathChanges) == 0 {
		ids := make([]string, 0, len(repoEntries))
		for _, e := range repoEntries {
			ids = append(ids, e.id)
		}
		return ids, true
	}

	var matched []string
	for _, e := range repoEntries {
		if pathChangesMatchContextDir(pathChanges, e.contextDir) {
			matched = append(matched, e.id)
		}
	}
	return matched, len(matched) > 1
}

func normalizeContextDir(raw string) string {
	cleaned := strings.Trim(path.Clean(strings.TrimSpace(raw)), "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}

func pathChangesMatchContextDir(patterns []string, contextDir string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, rawPat := range patterns {
		pat := strings.TrimPrefix(strings.TrimSpace(rawPat), "./")
		pat = strings.TrimPrefix(pat, "/")
		if pat == "" {
			continue
		}
		// Normalize Tekton PaC "***" recursive wildcard to doublestar "**".
		globPat := strings.ReplaceAll(pat, "***", "**")

		if !doublestar.ValidatePattern(globPat) {
			continue
		}
		// The repository root contains every path. Otherwise a glob intersects the
		// application if a prefix ending at a path separator matches its directory.
		if contextDir == "" {
			return true
		}
		for prefix := globPat; ; {
			if ok, _ := doublestar.Match(prefix, contextDir); ok {
				return true
			}
			i := strings.LastIndexByte(prefix, '/')
			if i < 0 {
				break
			}
			prefix = prefix[:i]
		}
	}
	return false
}

// RenderStarterPipeline generates a native Tekton PaC .tekton/ YAML starter populated with real application values.
func RenderStarterPipeline(
	cfg *conf.Devops,
	projectID, appID string,
	app *devopsv1.Application,
	conn *devopsv1.RepoConn,
	defaultBranch string,
	preset devopsv1.StarterPipelinePreset,
) *devopsv1.StarterPipeline {
	if strings.TrimSpace(defaultBranch) == "" {
		defaultBranch = "main"
	}
	if preset == devopsv1.StarterPipelinePreset_STARTER_PIPELINE_PRESET_UNSPECIFIED {
		preset = devopsv1.StarterPipelinePreset_STARTER_PIPELINE_PRESET_MAIN_BUILD_PUSH
	}

	contextDir := normalizeContextDir(app.GetSource().GetContextDir())
	contextParam := "."
	if contextDir != "" {
		contextParam = contextDir
	}
	registryHost := RegistryHost(cfg)
	if registryHost == "" {
		registryHost = "registry.plateau.localhost"
	}
	repoWebURL := strings.TrimRight(strings.TrimSpace(conn.GetRepoUrl()), "/")

	pathChangeLine := ""
	if contextDir != "" {
		pathChangeLine = fmt.Sprintf("    pipelinesascode.tekton.dev/on-path-change: \"[%s/***]\"\n", contextDir)
	}

	switch preset {
	case devopsv1.StarterPipelinePreset_STARTER_PIPELINE_PRESET_PULL_REQUEST_CHECK:
		pipelineName := appID + "-pr"
		filePath := ".tekton/" + pipelineName + ".yaml"
		rawYAML := fmt.Sprintf(`apiVersion: tekton.dev/v1
kind: PipelineRun
metadata:
  name: %s
  labels:
    devops.plateau.dev/application: %s
  annotations:
    pipelinesascode.tekton.dev/on-event: "[pull_request]"
    pipelinesascode.tekton.dev/on-target-branch: "[%s]"
%s    pipelinesascode.tekton.dev/max-keep-runs: "5"
spec:
  taskRunTemplate:
    podTemplate:
      securityContext:
        fsGroup: 65532
  params:
    - name: repo_url
      value: "{{ repo_url }}"
    - name: revision
      value: "{{ revision }}"
  pipelineSpec:
    params:
      - name: repo_url
      - name: revision
    workspaces:
      - name: source
      - name: basic-auth
      - name: local-root-ca
        optional: true
    tasks:
      - name: fetch-repository
        taskRef:
          resolver: cluster
          params:
            - name: kind
              value: task
            - name: name
              value: git-clone
            - name: namespace
              value: plateau
        workspaces:
          - name: output
            workspace: source
          - name: basic-auth
            workspace: basic-auth
          - name: ssl-ca-directory
            workspace: local-root-ca
        params:
          - name: url
            value: $(params.repo_url)
          - name: revision
            value: $(params.revision)
      - name: verify-source
        runAfter:
          - fetch-repository
        workspaces:
          - name: source
            workspace: source
        taskSpec:
          workspaces:
            - name: source
          steps:
            - name: check
              image: alpine:3.21
              workingDir: $(workspaces.source.path)/%s
              script: |
                #!/bin/sh
                set -eu
                echo "Verified pull request source in $(pwd)"
                ls -la
  workspaces:
    - name: source
      volumeClaimTemplate:
        spec:
          accessModes:
            - ReadWriteOnce
          resources:
            requests:
              storage: 1Gi
    - name: basic-auth
      secret:
        secretName: "{{ git_auth_secret }}"
    - name: local-root-ca
      configMap:
        name: plateau-local-root-ca
        optional: true
`, pipelineName, appID, defaultBranch, pathChangeLine, contextParam)
		return &devopsv1.StarterPipeline{
			FilePath:      filePath,
			PipelineName:  pipelineName,
			PresetLabel:   "PR 检查",
			RawYaml:       rawYAML,
			RepoWebUrl:    repoWebURL,
			DefaultBranch: defaultBranch,
		}

	default:
		pipelineName := appID + "-push"
		filePath := ".tekton/" + pipelineName + ".yaml"
		rawYAML := fmt.Sprintf(`apiVersion: tekton.dev/v1
kind: PipelineRun
metadata:
  name: %s
  labels:
    devops.plateau.dev/application: %s
  annotations:
    pipelinesascode.tekton.dev/on-event: "[push]"
    pipelinesascode.tekton.dev/on-target-branch: "[%s]"
%s    pipelinesascode.tekton.dev/max-keep-runs: "5"
spec:
  taskRunTemplate:
    podTemplate:
      securityContext:
        fsGroup: 65532
  params:
    - name: repo_url
      value: "{{ repo_url }}"
    - name: revision
      value: "{{ revision }}"
  pipelineSpec:
    params:
      - name: repo_url
      - name: revision
    workspaces:
      - name: source
      - name: basic-auth
      - name: registry-creds
      - name: local-root-ca
        optional: true
    tasks:
      - name: fetch-repository
        taskRef:
          resolver: cluster
          params:
            - name: kind
              value: task
            - name: name
              value: git-clone
            - name: namespace
              value: plateau
        workspaces:
          - name: output
            workspace: source
          - name: basic-auth
            workspace: basic-auth
          - name: ssl-ca-directory
            workspace: local-root-ca
        params:
          - name: url
            value: $(params.repo_url)
          - name: revision
            value: $(params.revision)
      - name: build-and-push
        runAfter:
          - fetch-repository
        taskRef:
          resolver: cluster
          params:
            - name: kind
              value: task
            - name: name
              value: buildkit-oci
            - name: namespace
              value: plateau
        workspaces:
          - name: source
            workspace: source
          - name: dockerconfig
            workspace: registry-creds
          - name: ssl-ca-directory
            workspace: local-root-ca
        params:
          - name: REGISTRY
            value: "%s"
          - name: PROJECT
            value: "%s"
          - name: APPLICATION
            value: "%s"
          - name: IMAGE_TAG
            value: "$(params.revision)"
          - name: CONTEXT
            value: "%s"
          - name: DOCKERFILE
            value: "Dockerfile"
  workspaces:
    - name: source
      volumeClaimTemplate:
        spec:
          accessModes:
            - ReadWriteOnce
          resources:
            requests:
              storage: 1Gi
    - name: basic-auth
      secret:
        secretName: "{{ git_auth_secret }}"
    - name: registry-creds
      secret:
        secretName: plateau-registry
    - name: local-root-ca
      configMap:
        name: plateau-local-root-ca
        optional: true
`, pipelineName, appID, defaultBranch, pathChangeLine, registryHost, projectID, appID, contextParam)
		return &devopsv1.StarterPipeline{
			FilePath:      filePath,
			PipelineName:  pipelineName,
			PresetLabel:   "主分支构建推送",
			RawYaml:       rawYAML,
			RepoWebUrl:    repoWebURL,
			DefaultBranch: defaultBranch,
		}
	}
}

func buildPipelineDTO(
	projectID string,
	rcCtx RepoConnContext,
	snap *RepoTektonSnapshot,
	rawFile RawTektonFile,
	apps []*devopsv1.Application,
	includeRawYAML bool,
) *devopsv1.Pipeline {
	parsed := ParseTektonPipelineYAML(rawFile.FileName, rawFile.RawYAML)
	matchedApps, shared := MatchApplicationsForRepo(apps, rcCtx.ConnID, parsed.ExplicitAppLabel, parsed.Trigger.GetPathChanges())

	dto := &devopsv1.Pipeline{
		Name:                  devopsv1.NewPipelineName(projectID, rcCtx.ConnID, rawFile.FileName).MustFormat(),
		PipelineId:            rawFile.FileName,
		PipelineName:          parsed.PipelineName,
		FilePath:              rawFile.FilePath,
		RepoConnId:            rcCtx.ConnID,
		RepoUrl:               rcCtx.Conn.GetRepoUrl(),
		Ref:                   snap.ResolvedRef,
		DefaultBranch:         snap.DefaultBranch,
		CommitSha:             rawFile.CommitSHA,
		WebUrl:                rawFile.WebURL,
		Trigger:               parsed.Trigger,
		MatchedApplicationIds: matchedApps,
		SharedAcrossRepo:      shared,
		ParseError:            parsed.ParseError,
	}
	if includeRawYAML {
		dto.RawYaml = rawFile.RawYAML
	}
	return dto
}

func findProjectApplication(apps []*devopsv1.Application, appID string) *devopsv1.Application {
	for _, app := range apps {
		if parsed, err := devopsv1.ParseApplicationName(app.GetName()); err == nil && parsed.Application == appID {
			return app
		}
	}
	return nil
}
