package biz

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/servora/crud"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ListArtifactReposOutput bundles project-level OCI repository summaries with registry health metadata.
type ListArtifactReposOutput struct {
	Items            []*devopsv1.ArtifactRepoSummary
	RegistryDegraded bool
	RegistryURL      string
}

// ListArtifactsOutput bundles paginated digest-grouped artifacts for one application with repository metadata.
type ListArtifactsOutput struct {
	Page             corecrud.ListResult[*devopsv1.Artifact]
	Repo             string
	RegistryWebURL   string
	RegistryExternal bool
	RegistryDegraded bool
}

// ArtifactUsecase aggregates OCI registry images with successful CI PipelineRuns by immutable digest.
type ArtifactUsecase struct {
	pipeRepo   PipelineRepo
	runRepo    PipelineRunRepo
	registry   OCIRegistry
	cfg        *conf.Devops
	listFields *slicecrud.ListFields[*devopsv1.Artifact]
}

// NewArtifactUsecase constructs ArtifactUsecase.
func NewArtifactUsecase(
	pipeRepo PipelineRepo,
	runRepo PipelineRunRepo,
	registry OCIRegistry,
	cfg *conf.Devops,
) (*ArtifactUsecase, error) {
	if pipeRepo == nil {
		return nil, fmt.Errorf("devops artifact usecase: pipeline repo is nil")
	}
	if runRepo == nil {
		return nil, fmt.Errorf("devops artifact usecase: pipeline run repo is nil")
	}
	if registry == nil {
		return nil, fmt.Errorf("devops artifact usecase: oci registry is nil")
	}
	normCfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	listFields, err := slicecrud.NewListFields[*devopsv1.Artifact](
		slicecrud.FilterOrderProtoFields[*devopsv1.Artifact](
			devopsv1.ArtifactFields.Digest,
			devopsv1.ArtifactFields.SizeBytes,
			devopsv1.ArtifactFields.PushTime,
		),
		slicecrud.FilterProtoFields[*devopsv1.Artifact](
			devopsv1.ArtifactFields.Platform,
			devopsv1.ArtifactFields.InRegistry,
		),
		slicecrud.DefaultOrder[*devopsv1.Artifact](devopsv1.ArtifactFields.PushTime, corecrud.OrderDescending),
		slicecrud.ProtoCursorKey[*devopsv1.Artifact](devopsv1.ArtifactFields.Digest, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("devops artifact usecase: build list fields: %w", err)
	}
	return &ArtifactUsecase{
		pipeRepo:   pipeRepo,
		runRepo:    runRepo,
		registry:   registry,
		cfg:        normCfg,
		listFields: listFields,
	}, nil
}

// ListArtifactRepos merges project Applications, built-in Zot repositories, and recent succeeded CI runs.
func (uc *ArtifactUsecase) ListArtifactRepos(
	ctx context.Context,
	projectID string,
	query string,
) (*ListArtifactReposOutput, error) {
	apps, err := uc.pipeRepo.ListProjectApplications(ctx, projectID)
	if err != nil {
		return nil, err
	}
	runsOut, err := uc.runRepo.ListPipelineRuns(ctx, projectID)
	if err != nil {
		return nil, err
	}
	zotRepos, regDegraded := uc.registry.ListProjectRepos(ctx, projectID)

	type repoEntry struct {
		repo           string
		repoPath       string
		appID          string
		appDisplayName string
		external       bool
		webURL         string
		zot            *RegistryRepoSummary
		runs           []*devopsv1.PipelineRun
	}

	entriesByKey := make(map[string]*repoEntry)
	ensureEntry := func(repo string) *repoEntry {
		norm := NormalizeOCIRepo(repo)
		key := strings.ToLower(norm)
		if existing, ok := entriesByKey[key]; ok {
			return existing
		}
		entry := &repoEntry{repo: norm, repoPath: norm}
		if rp, ok := uc.registry.IsBuiltInRepo(norm); ok {
			if shortPath, valid := MatchProjectRepoPath(projectID, rp); valid {
				entry.repoPath = shortPath
				entry.webURL = uc.registry.BuiltInRepoWebURL(rp)
			} else {
				entry.external = true
			}
		} else {
			entry.external = true
		}
		entriesByKey[key] = entry
		return entry
	}

	appRepoByID := make(map[string]string, len(apps))
	for _, app := range apps {
		parsed, parseErr := devopsv1.ParseApplicationName(app.GetName())
		if parseErr != nil {
			continue
		}
		repo := resolveApplicationArtifactRepo(uc.cfg, projectID, parsed.Application, app)
		if repo == "" || IsBuildCacheRepoPath(repo) {
			continue
		}
		appRepoByID[parsed.Application] = repo
		entry := ensureEntry(repo)
		if entry.appID == "" {
			entry.appID = parsed.Application
			entry.appDisplayName = app.GetDisplayName()
		}
	}

	for i := range zotRepos {
		zr := zotRepos[i]
		if _, valid := MatchProjectRepoPath(projectID, zr.RepoPath); !valid {
			continue
		}
		entry := ensureEntry(zr.FullRepo)
		cp := zr
		entry.zot = &cp
		entry.repoPath = zr.ShortPath
		entry.external = false
		entry.webURL = uc.registry.BuiltInRepoWebURL(zr.RepoPath)
	}

	for _, run := range runsOut.Items {
		if run.GetState() != devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED {
			continue
		}
		if _, ok := ValidateOCIDigest(run.GetImageDigest()); !ok {
			continue
		}
		runRepo, _, _ := ParseImageReference(run.GetImageUrl())
		if IsBuildCacheRepoPath(runRepo) {
			continue
		}
		if runRepo == "" && run.GetApplicationId() != "" {
			runRepo = appRepoByID[run.GetApplicationId()]
		}
		if runRepo == "" {
			continue
		}
		if rp, builtIn := uc.registry.IsBuiltInRepo(runRepo); builtIn {
			if _, valid := MatchProjectRepoPath(projectID, rp); !valid {
				continue
			}
		}
		entry := ensureEntry(runRepo)
		entry.runs = append(entry.runs, run)
	}

	keyword := strings.ToLower(strings.TrimSpace(query))
	out := make([]*devopsv1.ArtifactRepoSummary, 0, len(entriesByKey))
	for _, entry := range entriesByKey {
		latest, count := summarizeRepoArtifacts(projectID, entry.appID, entry.repo, entry.zot, entry.runs)
		summary := &devopsv1.ArtifactRepoSummary{
			Repo:                   entry.repo,
			RepoPath:               entry.repoPath,
			ApplicationId:          entry.appID,
			ApplicationDisplayName: entry.appDisplayName,
			RegistryExternal:       entry.external,
			RegistryWebUrl:         entry.webURL,
			ArtifactCount:          count,
			LatestArtifact:         latest,
		}
		if keyword != "" && !matchesArtifactRepoQuery(summary, keyword) {
			continue
		}
		out = append(out, summary)
	}

	slices.SortFunc(out, compareArtifactRepoSummaries)
	return &ListArtifactReposOutput{
		Items:            out,
		RegistryDegraded: regDegraded,
		RegistryURL:      uc.cfg.GetRegistryPublicUrl(),
	}, nil
}

// ListArtifacts aggregates immutable OCI image digests and linked successful CI runs for one Application.
func (uc *ArtifactUsecase) ListArtifacts(
	ctx context.Context,
	appName devopsv1.ApplicationName,
	keywordQuery string,
	listQuery corecrud.ListQuery,
) (*ListArtifactsOutput, error) {
	app, err := uc.pipeRepo.GetApplication(ctx, appName)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %q", ErrApplicationNotFound, appName.Application)
		}
		return nil, err
	}

	keyword := strings.ToLower(strings.TrimSpace(keywordQuery))
	fingerprint := []byte(strings.Join([]string{
		"devops.artifacts.v1",
		appName.Project,
		appName.Application,
		keyword,
	}, "|"))

	repo := resolveApplicationArtifactRepo(uc.cfg, appName.Project, appName.Application, app)
	if repo == "" {
		page, pageErr := slicecrud.List(nil, listQuery, uc.listFields, fingerprint)
		if pageErr != nil {
			return nil, pageErr
		}
		return &ListArtifactsOutput{Page: page}, nil
	}

	var (
		regImages        []RegistryImage
		regDegraded      bool
		registryExternal bool
		registryWebURL   string
	)
	if rp, builtIn := uc.registry.IsBuiltInRepo(repo); builtIn {
		if _, valid := MatchProjectRepoPath(appName.Project, rp); valid {
			registryWebURL = uc.registry.BuiltInRepoWebURL(rp)
			regImages, regDegraded = uc.registry.ListRepoImages(ctx, appName.Project, rp)
		} else {
			registryExternal = true
		}
	} else {
		registryExternal = true
	}

	runsOut, err := uc.runRepo.ListPipelineRuns(ctx, appName.Project)
	if err != nil {
		return nil, err
	}

	byDigest := make(map[string]*devopsv1.Artifact, len(regImages))
	for _, img := range regImages {
		digest, ok := ValidateOCIDigest(img.Digest)
		if !ok {
			continue
		}
		art := &devopsv1.Artifact{
			Name:       devopsv1.NewArtifactName(appName.Project, appName.Application, digest).MustFormat(),
			Digest:     digest,
			Repo:       repo,
			Tags:       SortArtifactTags(img.Tags),
			Platform:   strings.TrimSpace(img.Platform),
			SizeBytes:  img.SizeBytes,
			InRegistry: true,
		}
		if !img.PushTime.IsZero() {
			art.PushTime = timestamppb.New(img.PushTime.UTC())
		}
		byDigest[digest] = art
	}

	for _, run := range runsOut.Items {
		if run.GetState() != devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED {
			continue
		}
		if !runBelongsToApplication(run, appName.Application) {
			continue
		}
		digest, ok := ValidateOCIDigest(run.GetImageDigest())
		if !ok {
			continue
		}
		runRepo, buildTag, _ := ParseImageReference(run.GetImageUrl())
		if IsBuildCacheRepoPath(runRepo) {
			continue
		}
		if runRepo != "" && !strings.EqualFold(runRepo, repo) {
			continue
		}

		buildRun := toArtifactBuildRun(run, buildTag)
		art, exists := byDigest[digest]
		if !exists {
			art = &devopsv1.Artifact{
				Name:       devopsv1.NewArtifactName(appName.Project, appName.Application, digest).MustFormat(),
				Digest:     digest,
				Repo:       repo,
				InRegistry: false,
			}
			byDigest[digest] = art
		}
		art.Runs = append(art.Runs, buildRun)
		if !art.InRegistry && buildTag != "" {
			art.Tags = SortArtifactTags(append(art.Tags, buildTag))
		}
		runTime := pipelineRunFinishTime(run)
		if !runTime.IsZero() && (art.PushTime == nil || (!art.InRegistry && runTime.After(art.PushTime.AsTime()))) {
			art.PushTime = timestamppb.New(runTime.UTC())
		}
	}

	items := make([]*devopsv1.Artifact, 0, len(byDigest))
	for _, art := range byDigest {
		slices.SortFunc(art.Runs, compareArtifactBuildRuns)
		if keyword != "" && !matchesArtifactQuery(art, keyword) {
			continue
		}
		items = append(items, art)
	}

	page, err := slicecrud.List(items, listQuery, uc.listFields, fingerprint)
	if err != nil {
		return nil, err
	}
	return &ListArtifactsOutput{
		Page:             page,
		Repo:             repo,
		RegistryWebURL:   registryWebURL,
		RegistryExternal: registryExternal,
		RegistryDegraded: regDegraded,
	}, nil
}

func resolveApplicationArtifactRepo(cfg *conf.Devops, projectID, appID string, app *devopsv1.Application) string {
	if explicit := NormalizeOCIRepo(app.GetArtifact().GetRepo()); explicit != "" {
		return explicit
	}
	if strings.TrimSpace(app.GetSource().GetConnRef()) != "" {
		return DefaultAppArtifactRepo(cfg, projectID, appID)
	}
	return ""
}

func runBelongsToApplication(run *devopsv1.PipelineRun, appID string) bool {
	return run.GetApplicationId() == appID || slices.Contains(run.GetMatchedApplicationIds(), appID)
}

func toArtifactBuildRun(run *devopsv1.PipelineRun, buildTag string) *devopsv1.ArtifactBuildRun {
	completeTime := run.GetCompleteTime()
	if completeTime == nil {
		completeTime = run.GetCreateTime()
	}
	return &devopsv1.ArtifactBuildRun{
		PipelineRunUid: run.GetUid(),
		K8SName:        run.GetK8SName(),
		PipelineName:   run.GetPipelineName(),
		TargetBranch:   run.GetTargetBranch(),
		CommitSha:      run.GetCommitSha(),
		CommitTitle:    run.GetCommitTitle(),
		CommitUrl:      run.GetCommitUrl(),
		Actor:          run.GetActor(),
		BuildTag:       buildTag,
		CompleteTime:   completeTime,
		DurationMs:     run.GetDurationMs(),
		StorageSource:  run.GetStorageSource(),
	}
}

func summarizeRepoArtifacts(
	projectID, appID, repo string,
	zot *RegistryRepoSummary,
	runs []*devopsv1.PipelineRun,
) (*devopsv1.Artifact, int32) {
	runsByDigest := make(map[string][]*devopsv1.ArtifactBuildRun)
	newestRunTimeByDigest := make(map[string]time.Time)
	for _, run := range runs {
		digest, ok := ValidateOCIDigest(run.GetImageDigest())
		if !ok {
			continue
		}
		_, buildTag, _ := ParseImageReference(run.GetImageUrl())
		br := toArtifactBuildRun(run, buildTag)
		runsByDigest[digest] = append(runsByDigest[digest], br)
		if t := pipelineRunFinishTime(run); t.After(newestRunTimeByDigest[digest]) {
			newestRunTimeByDigest[digest] = t
		}
	}
	for digest := range runsByDigest {
		slices.SortFunc(runsByDigest[digest], compareArtifactBuildRuns)
	}

	if zot != nil && zot.LatestImage != nil {
		if digest, ok := ValidateOCIDigest(zot.LatestImage.Digest); ok {
			art := &devopsv1.Artifact{
				Digest:     digest,
				Repo:       repo,
				Tags:       SortArtifactTags(zot.LatestImage.Tags),
				Platform:   strings.TrimSpace(zot.LatestImage.Platform),
				SizeBytes:  zot.LatestImage.SizeBytes,
				InRegistry: true,
				Runs:       runsByDigest[digest],
			}
			if appID != "" {
				art.Name = devopsv1.NewArtifactName(projectID, appID, digest).MustFormat()
			}
			pushTime := zot.LatestImage.PushTime
			if pushTime.IsZero() {
				pushTime = newestRunTimeByDigest[digest]
			}
			if !pushTime.IsZero() {
				art.PushTime = timestamppb.New(pushTime.UTC())
			}
			count := zot.ArtifactCount
			if count <= 0 {
				count = 1
			}
			return art, count
		}
	}

	// Fallback to CI run history (external registry or registry degraded/empty).
	if len(runsByDigest) == 0 {
		return nil, 0
	}
	var bestDigest string
	var bestTime time.Time
	for digest, list := range runsByDigest {
		t := newestRunTimeByDigest[digest]
		if bestDigest == "" || t.After(bestTime) || (t.Equal(bestTime) && digest < bestDigest) {
			bestDigest = digest
			bestTime = t
		}
		_ = list
	}
	bestRuns := runsByDigest[bestDigest]
	var tags []string
	for _, br := range bestRuns {
		if br.GetBuildTag() != "" {
			tags = append(tags, br.GetBuildTag())
		}
	}
	art := &devopsv1.Artifact{
		Digest:     bestDigest,
		Repo:       repo,
		Tags:       SortArtifactTags(tags),
		InRegistry: false,
		Runs:       bestRuns,
	}
	if appID != "" {
		art.Name = devopsv1.NewArtifactName(projectID, appID, bestDigest).MustFormat()
	}
	if !bestTime.IsZero() {
		art.PushTime = timestamppb.New(bestTime.UTC())
	}
	return art, int32(len(runsByDigest))
}

func pipelineRunFinishTime(run *devopsv1.PipelineRun) time.Time {
	if run.GetCompleteTime() != nil {
		return run.GetCompleteTime().AsTime()
	}
	if run.GetStartTime() != nil {
		return run.GetStartTime().AsTime()
	}
	if run.GetCreateTime() != nil {
		return run.GetCreateTime().AsTime()
	}
	return time.Time{}
}

func compareArtifactBuildRuns(a, b *devopsv1.ArtifactBuildRun) int {
	var ta, tb time.Time
	if a.GetCompleteTime() != nil {
		ta = a.GetCompleteTime().AsTime()
	}
	if b.GetCompleteTime() != nil {
		tb = b.GetCompleteTime().AsTime()
	}
	if !ta.Equal(tb) {
		if ta.After(tb) {
			return -1
		}
		return 1
	}
	return strings.Compare(b.GetPipelineRunUid(), a.GetPipelineRunUid())
}

func compareArtifactRepoSummaries(a, b *devopsv1.ArtifactRepoSummary) int {
	var ta, tb time.Time
	if a.GetLatestArtifact().GetPushTime() != nil {
		ta = a.GetLatestArtifact().GetPushTime().AsTime()
	}
	if b.GetLatestArtifact().GetPushTime() != nil {
		tb = b.GetLatestArtifact().GetPushTime().AsTime()
	}
	aHas := a.GetLatestArtifact() != nil
	bHas := b.GetLatestArtifact() != nil
	if aHas != bHas {
		if aHas {
			return -1
		}
		return 1
	}
	if !ta.Equal(tb) {
		if ta.After(tb) {
			return -1
		}
		return 1
	}
	return strings.Compare(a.GetRepo(), b.GetRepo())
}

func matchesArtifactQuery(art *devopsv1.Artifact, keyword string) bool {
	if strings.Contains(strings.ToLower(art.GetDigest()), keyword) ||
		strings.Contains(strings.ToLower(art.GetPlatform()), keyword) {
		return true
	}
	for _, tag := range art.GetTags() {
		if strings.Contains(strings.ToLower(tag), keyword) {
			return true
		}
	}
	for _, r := range art.GetRuns() {
		if strings.Contains(strings.ToLower(r.GetPipelineName()), keyword) ||
			strings.Contains(strings.ToLower(r.GetTargetBranch()), keyword) ||
			strings.Contains(strings.ToLower(r.GetCommitSha()), keyword) ||
			strings.Contains(strings.ToLower(r.GetCommitTitle()), keyword) ||
			strings.Contains(strings.ToLower(r.GetActor()), keyword) ||
			strings.Contains(strings.ToLower(r.GetBuildTag()), keyword) {
			return true
		}
	}
	return false
}

func matchesArtifactRepoQuery(summary *devopsv1.ArtifactRepoSummary, keyword string) bool {
	if strings.Contains(strings.ToLower(summary.GetRepo()), keyword) ||
		strings.Contains(strings.ToLower(summary.GetRepoPath()), keyword) ||
		strings.Contains(strings.ToLower(summary.GetApplicationId()), keyword) ||
		strings.Contains(strings.ToLower(summary.GetApplicationDisplayName()), keyword) {
		return true
	}
	if summary.GetLatestArtifact() != nil {
		return matchesArtifactQuery(summary.GetLatestArtifact(), keyword)
	}
	return false
}
