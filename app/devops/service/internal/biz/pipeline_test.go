package biz_test

import (
	"context"
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestParseTektonPipelineYAML(t *testing.T) {
	t.Run("multi_doc_and_pac_annotations", func(t *testing.T) {
		raw := `apiVersion: v1
kind: ConfigMap
metadata:
  name: helper-cm
---
apiVersion: tekton.dev/v1
kind: PipelineRun
metadata:
  name: api-build-push
  labels:
    devops.plateau.dev/application: api
  annotations:
    pipelinesascode.tekton.dev/on-event: "[push, pull_request]"
    pipelinesascode.tekton.dev/on-target-branch: "[main, release/*]"
    pipelinesascode.tekton.dev/on-path-change: "[apps/api/***, shared/***]"
    pipelinesascode.tekton.dev/on-path-change-ignore: "[apps/api/docs/***]"
    pipelinesascode.tekton.dev/on-cel-expression: "event == 'push' && target_branch == 'main'"
    pipelinesascode.tekton.dev/on-comment: "^/retest"
spec: {}
`
		parsed := biz.ParseTektonPipelineYAML("api-push.yaml", raw)
		require.Empty(t, parsed.ParseError)
		require.Equal(t, "api-build-push", parsed.PipelineName)
		require.Equal(t, "api", parsed.ExplicitAppLabel)
		require.Equal(t, []string{"push", "pull_request"}, parsed.Trigger.GetEvents())
		require.Equal(t, []string{"main", "release/*"}, parsed.Trigger.GetTargetBranches())
		require.Equal(t, []string{"apps/api/***", "shared/***"}, parsed.Trigger.GetPathChanges())
		require.Equal(t, []string{"apps/api/docs/***"}, parsed.Trigger.GetPathChangeIgnores())
		require.Equal(t, "event == 'push' && target_branch == 'main'", parsed.Trigger.GetCelExpression())
		require.Equal(t, "^/retest", parsed.Trigger.GetComment())
	})

	t.Run("invalid_yaml_returns_parse_error", func(t *testing.T) {
		parsed := biz.ParseTektonPipelineYAML("broken.yaml", "apiVersion: [unterminated")
		require.Equal(t, "broken", parsed.PipelineName)
		require.NotEmpty(t, parsed.ParseError)
	})

	t.Run("validate_remaining_documents_without_replacing_first_run", func(t *testing.T) {
		const runs = `kind: PipelineRun
metadata:
  name: api-build
  labels:
    devops.plateau.dev/application: api
  annotations:
    pipelinesascode.tekton.dev/on-event: "[push]"
---
kind: PipelineRun
metadata:
  name: other
`
		valid := biz.ParseTektonPipelineYAML("build.yaml", runs)
		require.Empty(t, valid.ParseError)
		require.Equal(t, "api-build", valid.PipelineName)
		broken := biz.ParseTektonPipelineYAML("build.yaml", runs+"---\nkind: [unterminated")
		require.Contains(t, broken.ParseError, "YAML")
		require.Equal(t, "api-build", broken.PipelineName)
		require.Equal(t, "api", broken.ExplicitAppLabel)
		require.Equal(t, []string{"push"}, broken.Trigger.GetEvents())
	})
}

func TestMatchApplicationsForRepoMonorepo(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	apps := []*devopsv1.Application{
		{
			Name: devopsv1.NewApplicationName(projectID, "api").MustFormat(),
			Source: &devopsv1.SourceConfig{
				ConnRef:    proto.String("monorepo"),
				ContextDir: proto.String("apps/api"),
			},
		},
		{
			Name: devopsv1.NewApplicationName(projectID, "worker").MustFormat(),
			Source: &devopsv1.SourceConfig{
				ConnRef:    proto.String("monorepo"),
				ContextDir: proto.String("apps/worker"),
			},
		},
	}

	// Explicit label wins over path patterns.
	matched, shared := biz.MatchApplicationsForRepo(apps, "monorepo", "worker", []string{"apps/api/***"})
	require.Equal(t, []string{"worker"}, matched)
	require.False(t, shared)

	// Path change matches only apps/api.
	matched, shared = biz.MatchApplicationsForRepo(apps, "monorepo", "", []string{"apps/api/***"})
	require.Equal(t, []string{"api"}, matched)
	require.False(t, shared)

	// No path change in multi-app repo marks pipeline shared across repo.
	matched, shared = biz.MatchApplicationsForRepo(apps, "monorepo", "", nil)
	require.Equal(t, []string{"api", "worker"}, matched)
	require.True(t, shared)

	for _, tc := range []struct {
		pattern string
		want    []string
	}{
		{"apps/*/go.mod", []string{"api", "worker"}},
		{"apps/w*/docs/**/*.md", []string{"worker"}},
		{"**/config/service.toml", []string{"api", "worker"}},
		{"apps/api2/**", nil},
		{"apps/worker/[bad", nil},
	} {
		matched, shared := biz.MatchApplicationsForRepo(apps, "monorepo", "", []string{tc.pattern})
		require.Equal(t, tc.want, matched, tc.pattern)
		require.Equal(t, len(tc.want) > 1, shared, tc.pattern)
	}
	matched, _ = biz.MatchApplicationsForRepo(apps[:1], "monorepo", "", []string{"scripts/**"})
	require.Equal(t, []string{"api"}, matched)
	apps = append(apps, &devopsv1.Application{Name: devopsv1.NewApplicationName(projectID, "external").MustFormat()})
	matched, _ = biz.MatchApplicationsForRepo(apps, "", "", nil)
	require.Empty(t, matched, "a run without a repository must not be attributed to a deployment-only app")
}

func TestRenderStarterPipeline(t *testing.T) {
	cfg, err := biz.NormalizeConfig(&conf.Devops{})
	require.NoError(t, err)
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	app := &devopsv1.Application{
		Name: devopsv1.NewApplicationName(projectID, "api").MustFormat(),
		Source: &devopsv1.SourceConfig{
			ConnRef:    proto.String("monorepo"),
			ContextDir: proto.String("apps/api"),
		},
	}
	conn := &devopsv1.RepoConn{
		Name:    devopsv1.NewRepoConnName(projectID, "monorepo").MustFormat(),
		RepoUrl: proto.String("https://git.plateau.localhost/demo/monorepo"),
	}

	pushStarter := biz.RenderStarterPipeline(cfg, projectID, "api", app, conn, "main", devopsv1.StarterPipelinePreset_STARTER_PIPELINE_PRESET_MAIN_BUILD_PUSH)
	require.Equal(t, ".tekton/api-push.yaml", pushStarter.GetFilePath())
	require.True(t, len(pushStarter.GetRawYaml()) > 0 && pushStarter.GetRawYaml()[:len("apiVersion: tekton.dev/v1")] == "apiVersion: tekton.dev/v1")
	require.Contains(t, pushStarter.GetRawYaml(), "devops.plateau.dev/application: api")
	require.Contains(t, pushStarter.GetRawYaml(), `pipelinesascode.tekton.dev/on-path-change: "[apps/api/***]"`)
	require.Contains(t, pushStarter.GetRawYaml(), `value: "{{ repo_url }}"`)
	require.Contains(t, pushStarter.GetRawYaml(), `value: "{{ revision }}"`)
	require.Contains(t, pushStarter.GetRawYaml(), `secretName: "{{ git_auth_secret }}"`)
	require.Contains(t, pushStarter.GetRawYaml(), "name: IMAGE_URL")
	require.Contains(t, pushStarter.GetRawYaml(), "value: $(tasks.build-and-push.results.IMAGE_URL)")
	require.Contains(t, pushStarter.GetRawYaml(), "name: IMAGE_DIGEST")
	require.Contains(t, pushStarter.GetRawYaml(), "value: $(tasks.build-and-push.results.IMAGE_DIGEST)")
	require.Contains(t, pushStarter.GetRawYaml(), "value: git-clone")
	require.Contains(t, pushStarter.GetRawYaml(), "value: buildkit-oci")
	require.Contains(t, pushStarter.GetRawYaml(), "name: plateau-local-root-ca")
	require.Contains(t, pushStarter.GetRawYaml(), "optional: true")
	require.NotContains(t, pushStarter.GetRawYaml(), "Upstream syntax references")
	require.NotContains(t, pushStarter.GetRawYaml(), "https://pipelinesascode.com")

	// Ensure rendered starter YAML parses cleanly with zero errors.
	parsed := biz.ParseTektonPipelineYAML("api-push.yaml", pushStarter.GetRawYaml())
	require.Empty(t, parsed.ParseError)
	require.Equal(t, "api-push", parsed.PipelineName)
	require.Equal(t, "api", parsed.ExplicitAppLabel)
	require.Equal(t, []string{"push"}, parsed.Trigger.GetEvents())

	prStarter := biz.RenderStarterPipeline(cfg, projectID, "api", app, conn, "main", devopsv1.StarterPipelinePreset_STARTER_PIPELINE_PRESET_PULL_REQUEST_CHECK)
	require.Equal(t, ".tekton/api-pr.yaml", prStarter.GetFilePath())
	require.True(t, len(prStarter.GetRawYaml()) > 0 && prStarter.GetRawYaml()[:len("apiVersion: tekton.dev/v1")] == "apiVersion: tekton.dev/v1")
	require.Contains(t, prStarter.GetRawYaml(), `value: "{{ repo_url }}"`)
	require.Contains(t, prStarter.GetRawYaml(), `secretName: "{{ git_auth_secret }}"`)
	require.NotContains(t, prStarter.GetRawYaml(), "plateau-registry")
	require.NotContains(t, prStarter.GetRawYaml(), "Upstream syntax references")
	parsedPR := biz.ParseTektonPipelineYAML("api-pr.yaml", prStarter.GetRawYaml())
	require.Empty(t, parsedPR.ParseError)
	require.Equal(t, []string{"pull_request"}, parsedPR.Trigger.GetEvents())
}

type stubRepoConnRepo struct {
	lastInput   biz.RepoConnWriteInput
	storedDTO   *devopsv1.RepoConn
	storedEP    biz.GitEndpoint
	storedHook  string
	savedSecret string
}

func (s *stubRepoConnRepo) CheckRepoConnWrite(_ context.Context, name devopsv1.RepoConnName, url string, creating bool) error {
	if creating && s.storedDTO != nil && (name.MustFormat() == s.storedDTO.Name || url == s.storedDTO.GetRepoUrl()) {
		return biz.ErrAlreadyExists
	}
	return nil
}

func (s *stubRepoConnRepo) CreateRepoConn(_ context.Context, name devopsv1.RepoConnName, input biz.RepoConnWriteInput) (*devopsv1.RepoConn, error) {
	s.lastInput = input
	return &devopsv1.RepoConn{
		Name:             name.MustFormat(),
		RepoUrl:          proto.String(input.RepoURL),
		Provider:         proto.String(input.Provider),
		HasToken:         input.Token != "",
		HasWebhookSecret: input.WebhookSecret != "",
	}, nil
}

func (s *stubRepoConnRepo) GetRepoConn(_ context.Context, _ devopsv1.RepoConnName) (*devopsv1.RepoConn, error) {
	return s.storedDTO, nil
}

func (s *stubRepoConnRepo) GetRepoConnCredentials(_ context.Context, _ devopsv1.RepoConnName) (*devopsv1.RepoConn, biz.GitEndpoint, string, error) {
	return s.storedDTO, s.storedEP, s.storedHook, nil
}

func (s *stubRepoConnRepo) EnsureWebhookSecret(_ context.Context, name devopsv1.RepoConnName, _ string, secret string) (*devopsv1.RepoConn, error) {
	s.savedSecret = secret
	return &devopsv1.RepoConn{
		Name:             name.MustFormat(),
		HasToken:         true,
		HasWebhookSecret: secret != "",
	}, nil
}

func (s *stubRepoConnRepo) ListRepoConns(_ context.Context, _ string, _ corecrud.ListQuery) (corecrud.ListResult[*devopsv1.RepoConn], error) {
	return corecrud.ListResult[*devopsv1.RepoConn]{}, nil
}

func (s *stubRepoConnRepo) UpdateRepoConn(_ context.Context, _ devopsv1.RepoConnName, _ string, _ biz.RepoConnPatch) (*devopsv1.RepoConn, error) {
	return s.storedDTO, nil
}

func (s *stubRepoConnRepo) DeleteRepoConn(_ context.Context, _ devopsv1.RepoConnName, _ string, _ bool) error {
	return nil
}

type stubGitProvider struct {
	repos      []*devopsv1.DiscoveredRepo
	hookTarget string
	hookSecret string
	hookCalls  int
}

func (g *stubGitProvider) ListAccessibleRepos(_ context.Context, _ biz.GitEndpoint, _ string) ([]*devopsv1.DiscoveredRepo, error) {
	return g.repos, nil
}

func (g *stubGitProvider) EnsureWebhook(_ context.Context, _ biz.GitEndpoint, targetURL, secret string) error {
	g.hookCalls++
	g.hookTarget = targetURL
	g.hookSecret = secret
	return nil
}

func (g *stubGitProvider) ReadTektonFiles(_ context.Context, _ biz.GitEndpoint, _ string) (*biz.RepoTektonSnapshot, error) {
	return &biz.RepoTektonSnapshot{}, nil
}

func (g *stubGitProvider) ReadTektonFile(_ context.Context, _ biz.GitEndpoint, _, _ string) (*biz.RepoTektonSnapshot, *biz.RawTektonFile, error) {
	return &biz.RepoTektonSnapshot{}, &biz.RawTektonFile{}, nil
}

func TestRepoConnAutoWebhookAndDiscover(t *testing.T) {
	cfg, err := biz.NormalizeConfig(&conf.Devops{})
	require.NoError(t, err)
	repo := &stubRepoConnRepo{}
	gitProv := &stubGitProvider{
		repos: []*devopsv1.DiscoveredRepo{{FullName: "horonlee/hello-app", RepoUrl: "https://git.plateau.localhost/horonlee/hello-app"}},
	}
	uc, err := biz.NewRepoConnUsecase(repo, gitProv, cfg)
	require.NoError(t, err)

	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	plan := corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor())

	// 1. DiscoverRepos returns matching provider repositories.
	discovered, err := uc.DiscoverRepos(t.Context(), projectID, "forgejo", "", "pat-1", "", "")
	require.NoError(t, err)
	require.Len(t, discovered, 1)

	// 2. CreateRepoConn with autoSetupWebhook=true generates 64-char hex secret and configures PaC webhook.
	prep, err := plan.PrepareCreate(&devopsv1.RepoConn{
		RepoUrl: proto.String("horonlee/hello-app"),
		Credentials: &devopsv1.RepoCredentials{
			Token: proto.String("pat-1"),
		},
	})
	require.NoError(t, err)
	created, err := uc.CreateRepoConn(t.Context(), devopsv1.NewRepoConnName(projectID, ""), prep, true)
	require.NoError(t, err)
	require.True(t, created.GetHasWebhookSecret())
	require.Equal(t, 1, gitProv.hookCalls)
	require.Equal(t, cfg.GetPacWebhookUrl(), gitProv.hookTarget)
	require.Len(t, gitProv.hookSecret, 64)
	require.Equal(t, gitProv.hookSecret, repo.lastInput.WebhookSecret)

	// 3. External repository without pac_public_webhook_url fails with ErrWebhookUnsupported.
	extPrep, err := plan.PrepareCreate(&devopsv1.RepoConn{
		RepoUrl: proto.String("https://github.com/acme/demo"),
		Credentials: &devopsv1.RepoCredentials{
			Token: proto.String("gh-pat"),
		},
	})
	require.NoError(t, err)
	_, err = uc.CreateRepoConn(t.Context(), devopsv1.NewRepoConnName(projectID, "acme-demo"), extPrep, true)
	require.ErrorIs(t, err, biz.ErrWebhookUnsupported)

	// 4. SetupRepoWebhook on existing connection generates and persists webhook secret.
	repo.storedDTO = &devopsv1.RepoConn{Name: devopsv1.NewRepoConnName(projectID, "horonlee-hello-app").MustFormat()}
	repo.storedEP = biz.GitEndpoint{
		Provider: "forgejo",
		RepoURL:  "https://git.plateau.localhost/horonlee/hello-app",
		Token:    "pat-1",
	}
	synced, err := uc.SetupRepoWebhook(t.Context(), devopsv1.NewRepoConnName(projectID, "horonlee-hello-app"))
	require.NoError(t, err)
	require.True(t, synced.GetHasWebhookSecret())
	require.Len(t, repo.savedSecret, 64)
	require.Equal(t, repo.savedSecret, gitProv.hookSecret)
}
