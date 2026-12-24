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
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type recordingGitProvider struct {
	stubGitProvider
	discovery []biz.GitEndpoint
	hook      biz.GitEndpoint
}

func (g *recordingGitProvider) ListAccessibleRepos(_ context.Context, ep biz.GitEndpoint, _ string) ([]*devopsv1.DiscoveredRepo, error) {
	g.discovery = append(g.discovery, ep)
	return nil, nil
}

func (g *recordingGitProvider) EnsureWebhook(ctx context.Context, ep biz.GitEndpoint, target, secret string) error {
	g.hook = ep
	return g.stubGitProvider.EnsureWebhook(ctx, ep, target, secret)
}

func TestDiscoverReposBindsStoredTokenToProvider(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	repo := &stubRepoConnRepo{storedEP: biz.GitEndpoint{
		Provider:    "gitlab",
		RepoURL:     "https://git.example/team/project",
		ProviderURL: "https://git.example/Instance",
		Token:       "saved-token",
	}}
	git := &recordingGitProvider{}
	uc, err := biz.NewRepoConnUsecase(repo, git, &conf.Devops{})
	require.NoError(t, err)

	for _, request := range []struct{ provider, base string }{
		{"github", ""},
		{"gitlab", "https://other.example/Instance"},
		{"gitlab", "https://git.example/instance"},
		{"gitlab", "https://git.example:8443/Instance"},
		{"gitlab", "http://git.example/Instance"},
	} {
		_, err := uc.DiscoverRepos(t.Context(), projectID, request.provider, request.base, "", "source", "")
		require.ErrorIs(t, err, biz.ErrInvalidSpec)
	}
	require.Empty(t, git.discovery)

	_, err = uc.DiscoverRepos(t.Context(), projectID, " GitLab ", "https://GIT.EXAMPLE/Instance/", "", "source", "")
	require.NoError(t, err)
	require.Equal(t, "saved-token", git.discovery[0].Token)
	require.Equal(t, "https://git.example/Instance", git.discovery[0].ProviderURL)

	// Without an explicit API base, the stored repository's origin wins over the public SaaS default.
	repo.storedEP.ProviderURL = ""
	_, err = uc.DiscoverRepos(t.Context(), projectID, "", "", "", "source", "")
	require.NoError(t, err)
	require.Equal(t, "https://git.example", git.discovery[1].ProviderURL)
	require.Equal(t, "saved-token", git.discovery[1].Token)

	// The editor still includes the connection ID when supplying a fresh token.
	_, err = uc.DiscoverRepos(t.Context(), projectID, "github", "https://new.example", "new-token", "source", "")
	require.NoError(t, err)
	require.Equal(t, "github", git.discovery[2].Provider)
	require.Equal(t, "https://new.example", git.discovery[2].ProviderURL)
	require.Equal(t, "new-token", git.discovery[2].Token)

	repo.storedDTO = &devopsv1.RepoConn{Provider: &repo.storedEP.Provider, RepoUrl: &repo.storedEP.RepoURL}
	_, err = uc.DiscoverRepos(t.Context(), projectID, "", "", "rotated-token", "source", "")
	require.NoError(t, err)
	require.Equal(t, "gitlab", git.discovery[3].Provider)
	require.Equal(t, "https://git.example", git.discovery[3].ProviderURL)
	require.Equal(t, "rotated-token", git.discovery[3].Token)
}

func TestUpdateRepoConnBindsStoredCredentialsBeforeSavingOrSyncing(t *testing.T) {
	name := devopsv1.NewRepoConnName("01a2643d-51fe-7d22-b818-23bddb9903a8", "source")
	stored := biz.GitEndpoint{
		Provider:    "gitlab",
		RepoURL:     "https://git.example/team/project",
		ProviderURL: "https://git.example/Instance",
		Token:       "saved-token",
	}
	repo := &stubRepoConnRepo{
		storedDTO: &devopsv1.RepoConn{
			Name: name.MustFormat(), Etag: "12", RepoUrl: &stored.RepoURL,
			Provider: &stored.Provider, ProviderUrl: &stored.ProviderURL,
		},
		storedEP: stored, storedHook: "saved-hook",
	}
	git := &recordingGitProvider{}
	uc, err := biz.NewRepoConnUsecase(repo, git, &conf.Devops{PacPublicWebhookUrl: proto.String("https://hooks.example/pac")})
	require.NoError(t, err)
	plan := corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor())
	update := func(auto bool, input *devopsv1.RepoConn, paths ...string) error {
		t.Helper()
		input.Name, input.Etag = name.MustFormat(), repo.storedDTO.GetEtag()
		prepared, err := plan.PrepareUpdate(input, &fieldmaskpb.FieldMask{Paths: paths})
		require.NoError(t, err)
		_, err = uc.UpdateRepoConn(t.Context(), name, prepared, auto)
		return err
	}

	for _, auto := range []bool{false, true} {
		require.ErrorIs(t, update(auto, &devopsv1.RepoConn{RepoUrl: proto.String("https://new.example/team/project")}, "repo_url"), biz.ErrInvalidSpec)
		require.ErrorIs(t, update(auto, &devopsv1.RepoConn{ProviderUrl: proto.String("https://git.example/other")}, "provider_url"), biz.ErrInvalidSpec)
		require.ErrorIs(t, update(auto, &devopsv1.RepoConn{Provider: proto.String("github")}, "provider"), biz.ErrInvalidSpec)
	}
	move := &devopsv1.RepoConn{
		RepoUrl:     proto.String("https://new.example/team/project"),
		ProviderUrl: proto.String("https://new.example"),
		Credentials: &devopsv1.RepoCredentials{Token: proto.String("new-token")},
	}
	require.ErrorIs(t, update(false, move, "repo_url", "provider_url", "credentials.token"), biz.ErrInvalidSpec)
	require.Zero(t, git.hookCalls)

	// Mirrors the unchanged address fields submitted together by the edit form.
	require.NoError(t, update(true, &devopsv1.RepoConn{
		RepoUrl: proto.String("https://GIT.EXAMPLE/team/project.git/"), Provider: proto.String("GitLab"),
		ProviderUrl: proto.String("https://GIT.EXAMPLE/Instance/"),
	}, "repo_url", "provider", "provider_url"))
	require.Equal(t, stored, git.hook)
	require.Equal(t, "saved-hook", git.hookSecret)

	require.NoError(t, update(true, move, "repo_url", "provider_url", "credentials.token"))
	require.Equal(t, "new-token", git.hook.Token)
	require.Equal(t, "https://new.example", git.hook.ProviderURL)
	require.NotEqual(t, "saved-hook", git.hookSecret)
	require.Len(t, git.hookSecret, 64)
}
