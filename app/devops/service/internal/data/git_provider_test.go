package data

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestGitProviderForgejoInternalRoutingAndIdempotentWebhook(t *testing.T) {
	var (
		mu          sync.Mutex
		hooks       []giteaHook
		createCount int
		patchCount  int
	)

	yamlText := "apiVersion: tekton.dev/v1\nkind: PipelineRun\nmetadata:\n  name: hello-push\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token good-pat" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/repos":
			_ = json.NewEncoder(w).Encode([]giteaRepoResponse{
				{
					Name:          "hello-app",
					FullName:      "horonlee/hello-app",
					HTMLURL:       "http://127.0.0.1/horonlee/hello-app",
					DefaultBranch: "main",
					Private:       false,
					Owner: struct {
						Login    string `json:"login"`
						Username string `json:"username"`
						FullName string `json:"full_name"`
					}{Login: "horonlee"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/horonlee/hello-app":
			_ = json.NewEncoder(w).Encode(giteaRepoResponse{
				Name:          "hello-app",
				FullName:      "horonlee/hello-app",
				DefaultBranch: "main",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/horonlee/hello-app/hooks":
			mu.Lock()
			defer mu.Unlock()
			_ = json.NewEncoder(w).Encode(hooks)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/horonlee/hello-app/hooks":
			mu.Lock()
			defer mu.Unlock()
			var body giteaHook
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			body.ID = 101
			hooks = append(hooks, body)
			createCount++
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/repos/horonlee/hello-app/hooks/101":
			mu.Lock()
			defer mu.Unlock()
			var body giteaHook
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			hooks[0].Config = body.Config
			hooks[0].Events = body.Events
			patchCount++
			_ = json.NewEncoder(w).Encode(hooks[0])
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/horonlee/hello-app/contents/.tekton":
			_ = json.NewEncoder(w).Encode([]giteaContentEntry{
				{Name: "hello-push.yaml", Path: ".tekton/hello-push.yaml", Type: "file"},
				{Name: "README.md", Path: ".tekton/README.md", Type: "file"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/horonlee/hello-app/contents/.tekton/hello-push.yaml":
			_ = json.NewEncoder(w).Encode(giteaContentEntry{
				Name:          "hello-push.yaml",
				Path:          ".tekton/hello-push.yaml",
				Type:          "file",
				LastCommitSHA: "abcdef1234567890",
				HTMLURL:       "https://git.plateau.localhost/horonlee/hello-app/src/branch/main/.tekton/hello-push.yaml",
				Content:       base64.StdEncoding.EncodeToString([]byte(yamlText)),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/horonlee/empty-app":
			_ = json.NewEncoder(w).Encode(giteaRepoResponse{Name: "empty-app", DefaultBranch: "main"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/horonlee/empty-app/contents/.tekton":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	cfg, err := biz.NormalizeConfig(&conf.Devops{
		ForgejoPublicUrl:   proto.String("https://git.plateau.localhost"),
		ForgejoInternalUrl: proto.String(srv.URL),
	})
	require.NoError(t, err)
	gp := &gitProvider{
		cfg:            cfg,
		internalClient: srv.Client(),
		externalClient: srv.Client(),
	}

	ep := biz.GitEndpoint{
		Provider:    "forgejo",
		ProviderURL: "https://git.plateau.localhost",
		RepoURL:     "https://git.plateau.localhost/horonlee/hello-app",
		Token:       "good-pat",
	}

	// DiscoverRepos returns matched repositories.
	repos, err := gp.ListAccessibleRepos(t.Context(), ep, "hello")
	require.NoError(t, err)
	require.Len(t, repos, 1)
	require.Equal(t, "horonlee/hello-app", repos[0].GetFullName())

	// Invalid token maps to ErrGitAuthFailed and keeps the provider-reported reason.
	badEP := ep
	badEP.Token = "wrong"
	_, err = gp.ListAccessibleRepos(t.Context(), badEP, "")
	require.ErrorIs(t, err, biz.ErrGitAuthFailed)
	require.Equal(t, "unauthorized", biz.GitUpstreamDetail(err))

	require.Equal(t,
		"token does not have at least one of required scope(s): [read:user]",
		providerErrorMessage([]byte(`{"message":"token does not have at least one of required scope(s): [read:user]","url":"x"}`)),
	)
	require.Equal(t,
		"The request requires higher privileges than provided by the access token.",
		providerErrorMessage([]byte(`{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`)),
	)

	// Idempotent EnsureWebhook: first creates, second patches in place.
	const hookTarget = "http://pipelines-as-code-controller.pipelines-as-code.svc.cluster.local:8080"
	require.NoError(t, gp.EnsureWebhook(t.Context(), ep, hookTarget, "sec-1"))
	require.NoError(t, gp.EnsureWebhook(t.Context(), ep, hookTarget, "sec-2"))
	require.Equal(t, 1, createCount)
	require.Equal(t, 1, patchCount)
	require.Equal(t, "sec-2", hooks[0].Config["secret"])

	// ReadTektonFiles reads only .yaml/.yml files and skips README.md.
	snap, err := gp.ReadTektonFiles(t.Context(), ep, "")
	require.NoError(t, err)
	require.Equal(t, "main", snap.DefaultBranch)
	require.Equal(t, devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_PRESENT, snap.DirState)
	require.Len(t, snap.Files, 1)
	require.Equal(t, "hello-push.yaml", snap.Files[0].FileName)
	require.Equal(t, "abcdef1234567890", snap.Files[0].CommitSHA)
	require.Equal(t, yamlText, snap.Files[0].RawYAML)

	// Missing .tekton/ directory returns MISSING without error.
	emptyEP := ep
	emptyEP.RepoURL = "https://git.plateau.localhost/horonlee/empty-app"
	emptySnap, err := gp.ReadTektonFiles(t.Context(), emptyEP, "")
	require.NoError(t, err)
	require.Equal(t, devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_MISSING, emptySnap.DirState)
	require.Empty(t, emptySnap.Files)
}

func TestGitProviderGitHubAndGitLabDrivers(t *testing.T) {
	t.Run("github", func(t *testing.T) {
		var hooks []githubHook
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "Bearer gh-token", r.Header.Get("Authorization"))
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v3/user/repos":
				_ = json.NewEncoder(w).Encode([]githubRepoResponse{{
					Name: "demo", FullName: "acme/demo", HTMLURL: "https://github.example.com/acme/demo", DefaultBranch: "main",
				}})
			case r.Method == http.MethodGet && r.URL.Path == "/api/v3/repos/acme/demo/hooks":
				_ = json.NewEncoder(w).Encode(hooks)
			case r.Method == http.MethodPost && r.URL.Path == "/api/v3/repos/acme/demo/hooks":
				hooks = append(hooks, githubHook{ID: 7, Active: true, Config: map[string]string{"url": "https://pac.example.com"}})
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(hooks[0])
			case r.Method == http.MethodPatch && r.URL.Path == "/api/v3/repos/acme/demo/hooks/7":
				_ = json.NewEncoder(w).Encode(hooks[0])
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		cfg, err := biz.NormalizeConfig(&conf.Devops{})
		require.NoError(t, err)
		gp := &gitProvider{cfg: cfg, internalClient: srv.Client(), externalClient: srv.Client()}
		ep := biz.GitEndpoint{Provider: "github", ProviderURL: srv.URL, RepoURL: srv.URL + "/acme/demo", Token: "gh-token"}

		repos, err := gp.ListAccessibleRepos(t.Context(), ep, "")
		require.NoError(t, err)
		require.Len(t, repos, 1)
		require.NoError(t, gp.EnsureWebhook(t.Context(), ep, "https://pac.example.com", "s1"))
		require.NoError(t, gp.EnsureWebhook(t.Context(), ep, "https://pac.example.com", "s2"))
		require.Len(t, hooks, 1)
	})

	t.Run("gitlab", func(t *testing.T) {
		var hooks []gitlabHook
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "gl-token", r.Header.Get("PRIVATE-TOKEN"))
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects":
				_ = json.NewEncoder(w).Encode([]gitlabProjectResponse{{
					Name: "svc", PathWithNamespace: "group/sub/svc", WebURL: "https://gitlab.example.com/group/sub/svc", DefaultBranch: "main", Visibility: "private",
				}})
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/hooks"):
				_ = json.NewEncoder(w).Encode(hooks)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/hooks"):
				hooks = append(hooks, gitlabHook{ID: 9, URL: "https://pac.example.com"})
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(hooks[0])
			case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/hooks/9"):
				_ = json.NewEncoder(w).Encode(hooks[0])
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		cfg, err := biz.NormalizeConfig(&conf.Devops{})
		require.NoError(t, err)
		gp := &gitProvider{cfg: cfg, internalClient: srv.Client(), externalClient: srv.Client()}
		ep := biz.GitEndpoint{Provider: "gitlab", ProviderURL: srv.URL, RepoURL: srv.URL + "/group/sub/svc", Token: "gl-token"}

		repos, err := gp.ListAccessibleRepos(t.Context(), ep, "")
		require.NoError(t, err)
		require.Len(t, repos, 1)
		require.True(t, repos[0].GetPrivate())
		require.NoError(t, gp.EnsureWebhook(t.Context(), ep, "https://pac.example.com", "s1"))
		require.NoError(t, gp.EnsureWebhook(t.Context(), ep, "https://pac.example.com", "s2"))
		require.Len(t, hooks, 1)
	})
}

func TestReadTektonFilesDistinguishesMissingRefFromMissingDirectory(t *testing.T) {
	for _, tc := range []struct {
		provider string
		repo     string
		root     string
	}{
		{"forgejo", "/api/v1/repos/acme/demo", "/contents"},
		{"gitea", "/api/v1/repos/acme/demo", "/contents"},
		{"github", "/api/v3/repos/acme/demo", "/contents"},
		{"gitlab", "/api/v4/projects/acme/demo", "/repository/tree"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.repo {
					_, _ = w.Write([]byte(`{"default_branch":"main"}`))
					return
				}
				ref := r.URL.Query().Get("ref")
				if r.URL.Path == tc.repo+tc.root+"/.tekton" || r.URL.Query().Get("path") == ".tekton" {
					if tc.provider == "gitlab" && ref == "legacy" {
						_, _ = w.Write([]byte(`[]`))
						return
					}
					http.NotFound(w, r)
					return
				}
				if r.URL.Path == tc.repo+tc.root {
					switch ref {
					case "feature/api+ui", "legacy":
						_, _ = w.Write([]byte(`[{"name":"README.md"}]`))
						return
					case "restricted":
						w.WriteHeader(http.StatusForbidden)
						return
					case "outage":
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
				http.NotFound(w, r)
			}))
			t.Cleanup(srv.Close)
			cfg, err := biz.NormalizeConfig(&conf.Devops{})
			require.NoError(t, err)
			gp := gitProvider{cfg: cfg, externalClient: srv.Client()}
			ep := biz.GitEndpoint{Provider: tc.provider, ProviderURL: srv.URL, RepoURL: srv.URL + "/acme/demo"}

			for _, ref := range []string{"feature/api+ui", "legacy"} {
				snap, err := gp.ReadTektonFiles(t.Context(), ep, ref)
				require.NoError(t, err)
				require.Equal(t, devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_MISSING, snap.DirState)
			}
			missing, err := gp.ReadTektonFiles(t.Context(), ep, "feature/gone")
			require.NoError(t, err)
			require.Equal(t, devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_UNREACHABLE, missing.DirState)
			require.Contains(t, missing.DirMessage, "feature/gone")
			require.Contains(t, missing.DirMessage, "找不到")

			_, err = gp.ReadTektonFiles(t.Context(), ep, "restricted")
			require.ErrorIs(t, err, biz.ErrGitAuthFailed)
			_, err = gp.ReadTektonFiles(t.Context(), ep, "outage")
			require.ErrorIs(t, err, biz.ErrGitUpstreamUnavailable)
		})
	}
}

func TestGitProviderSSRFBlockedBySafeHTTP(t *testing.T) {
	cfg, err := biz.NormalizeConfig(&conf.Devops{})
	require.NoError(t, err)
	gp, err := NewGitProvider(&Data{cfg: cfg})
	require.NoError(t, err)

	_, err = gp.ListAccessibleRepos(t.Context(), biz.GitEndpoint{
		Provider:    "github",
		ProviderURL: "http://127.0.0.1:8080",
		Token:       "tok",
	}, "")
	require.ErrorIs(t, err, biz.ErrGitUpstreamUnavailable)

	snap, err := gp.ReadTektonFiles(t.Context(), biz.GitEndpoint{
		Provider: "generic",
		RepoURL:  "https://example.com/a/b",
	}, "")
	require.NoError(t, err)
	require.Equal(t, devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_UNSUPPORTED_PROVIDER, snap.DirState)
}
