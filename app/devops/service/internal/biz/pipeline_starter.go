package biz

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/assets"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
)

var starterTemplates = template.Must(
	template.New("tekton").
		Delims("[[", "]]").
		ParseFS(assets.TektonFS, "tekton/*.yaml.tmpl"),
)

type starterPipelineTemplateData struct {
	PipelineName  string
	ProjectID     string
	AppID         string
	DefaultBranch string
	ContextDir    string
	ContextParam  string
	RegistryHost  string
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

	templateName := "main-push.yaml.tmpl"
	pipelineName := appID + "-push"
	presetLabel := "主分支构建推送"
	if preset == devopsv1.StarterPipelinePreset_STARTER_PIPELINE_PRESET_PULL_REQUEST_CHECK {
		templateName = "pr-check.yaml.tmpl"
		pipelineName = appID + "-pr"
		presetLabel = "PR 检查"
	}

	var buf bytes.Buffer
	if err := starterTemplates.ExecuteTemplate(&buf, templateName, starterPipelineTemplateData{
		PipelineName:  pipelineName,
		ProjectID:     projectID,
		AppID:         appID,
		DefaultBranch: defaultBranch,
		ContextDir:    contextDir,
		ContextParam:  contextParam,
		RegistryHost:  registryHost,
	}); err != nil {
		panic(fmt.Sprintf("render starter pipeline template %q: %v", templateName, err))
	}

	return &devopsv1.StarterPipeline{
		FilePath:      ".tekton/" + pipelineName + ".yaml",
		PipelineName:  pipelineName,
		PresetLabel:   presetLabel,
		RawYaml:       buf.String(),
		RepoWebUrl:    repoWebURL,
		DefaultBranch: defaultBranch,
	}
}
