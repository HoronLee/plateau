package data

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func newTestOCITokenSigner(t *testing.T) (*biz.OCITokenSigner, *rsa.PublicKey) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	signer, err := biz.NewOCITokenSignerFromPEM(keyPEM, "https://registry.plateau.localhost", "zot", 5*time.Minute)
	require.NoError(t, err)
	return signer, &priv.PublicKey
}

func assertInternalServiceToken(t *testing.T, r *http.Request, pub *rsa.PublicKey) *biz.OCITokenClaims {
	t.Helper()
	auth := r.Header.Get("Authorization")
	require.True(t, strings.HasPrefix(auth, "Bearer "), "expected Bearer token header")
	claims := &biz.OCITokenClaims{}
	parsed, err := jwt.ParseWithClaims(strings.TrimPrefix(auth, "Bearer "), claims, func(_ *jwt.Token) (any, error) {
		return pub, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithAudience("zot"), jwt.WithIssuer("https://registry.plateau.localhost"))
	require.NoError(t, err)
	require.True(t, parsed.Valid)
	require.Equal(t, "service:devops", claims.Subject)
	for _, entry := range claims.Access {
		for _, act := range entry.Actions {
			require.NotEqual(t, "push", act)
			require.NotEqual(t, "delete", act)
		}
	}
	return claims
}

func TestOCIRegistry_ZotGraphQLAndIsolation(t *testing.T) {
	const (
		projA   = "proj-a"
		digest1 = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
		digest2 = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	)
	signer, pub := newTestOCITokenSigner(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertInternalServiceToken(t, r, pub)
		require.Equal(t, "/v2/_zot/ext/search", r.URL.Path)
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		w.Header().Set("Content-Type", "application/json")

		if strings.Contains(body.Query, "RepoListWithNewestImage") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"RepoListWithNewestImage": map[string]any{
						"Results": []map[string]any{
							{
								"Name": projA + "/hello-app",
								"NewestImage": map[string]any{
									"Tag":         "latest",
									"Digest":      digest1,
									"Size":        "1048576",
									"LastUpdated": "2026-12-26T05:00:00Z",
								},
							},
							// Must be excluded: buildcache
							{"Name": projA + "/buildcache/hello-app"},
							// Must be excluded: different project
							{"Name": "proj-b/secret-app"},
						},
					},
				},
			})
			return
		}

		require.NotContains(t, body.Query, "Variant")
		require.Equal(t, projA+"/hello-app", body.Variables["repo"])
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"ImageList": map[string]any{
					"Results": []map[string]any{
						{
							"RepoName":      projA + "/hello-app",
							"Tag":           "latest",
							"Digest":        digest1,
							"Size":          "2097152",
							"PushTimestamp": "2026-12-26T05:00:00Z",
							"LastUpdated":   "2026-12-26T04:00:00Z",
							"Manifests": []map[string]any{
								{"Digest": digest1, "Size": "1048576", "Platform": map[string]any{"Os": "linux", "Arch": "amd64"}},
								{"Digest": digest1, "Size": "1048576", "Platform": map[string]any{"Os": "linux", "Arch": "arm64"}},
							},
						},
						{
							"RepoName":      projA + "/hello-app",
							"Tag":           "v1.2.0",
							"Digest":        digest1,
							"Size":          "2097152",
							"PushTimestamp": "2026-12-26T05:01:00Z",
							"LastUpdated":   "2026-12-26T04:00:00Z",
						},
						{
							"RepoName":      projA + "/hello-app",
							"Tag":           "0123456789abcdef0123456789abcdef01234567",
							"Digest":        digest2,
							"Size":          "512000",
							"PushTimestamp": "2026-12-25T10:00:00Z",
							"LastUpdated":   "2026-12-25T09:00:00Z",
							"Manifests": []map[string]any{
								{"Digest": digest2, "Size": "512000", "Platform": map[string]any{"Os": "linux", "Arch": "amd64"}},
							},
						},
					},
				},
			},
		})
	}))
	t.Cleanup(srv.Close)

	reg, err := NewOCIRegistry(&conf.Devops{
		RegistryPublicUrl: proto.String("https://registry.plateau.localhost"),
		RegistryUrl:       proto.String(srv.URL),
	}, signer, nil)
	require.NoError(t, err)

	rp, ok := reg.IsBuiltInRepo("registry.plateau.localhost/" + projA + "/hello-app")
	require.True(t, ok)
	require.Equal(t, projA+"/hello-app", rp)
	require.Equal(t, "https://registry.plateau.localhost/image/proj-a%2Fhello-app", reg.BuiltInRepoWebURL(rp))

	repos, degraded := reg.ListProjectRepos(t.Context(), projA)
	require.False(t, degraded)
	require.Len(t, repos, 1)
	require.Equal(t, "hello-app", repos[0].ShortPath)
	require.Equal(t, int32(2), repos[0].ArtifactCount)
	require.NotNil(t, repos[0].LatestImage)
	require.Equal(t, digest1, repos[0].LatestImage.Digest)
	require.Equal(t, []string{"latest", "v1.2.0"}, repos[0].LatestImage.Tags)
	require.Equal(t, "linux/amd64, linux/arm64", repos[0].LatestImage.Platform)

	// Cross-project and buildcache queries must be rejected before touching Zot.
	crossImgs, crossDeg := reg.ListRepoImages(t.Context(), projA, "proj-b/secret-app")
	require.False(t, crossDeg)
	require.Empty(t, crossImgs)
	cacheImgs, cacheDeg := reg.ListRepoImages(t.Context(), projA, projA+"/buildcache/hello-app")
	require.False(t, cacheDeg)
	require.Empty(t, cacheImgs)
}

func TestOCIRegistry_OCIv2FallbackAndDegraded(t *testing.T) {
	const (
		projA   = "proj-a"
		digest1 = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)
	signer, pub := newTestOCITokenSigner(t)

	failAll := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := assertInternalServiceToken(t, r, pub)
		if failAll {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/v2/_zot/ext/search":
			http.NotFound(w, r)
		case "/v2/_catalog":
			require.Contains(t, claims.Access, biz.OCIAccessEntry{Type: "repository", Name: "", Actions: []string{"pull"}})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"repositories": []string{projA + "/api", projA + "/buildcache/api", "other-proj/api"},
			})
		case "/v2/" + projA + "/api/tags/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"tags": []string{"v1", "latest"}})
		case "/v2/" + projA + "/api/manifests/v1", "/v2/" + projA + "/api/manifests/latest":
			w.Header().Set("Docker-Content-Digest", digest1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"config": map[string]any{"size": 1000},
				"layers": []map[string]any{{"size": 4000}, {"size": 5000}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	reg, err := NewOCIRegistry(&conf.Devops{
		RegistryPublicUrl: proto.String("https://registry.plateau.localhost"),
		RegistryUrl:       proto.String(srv.URL),
	}, signer, nil)
	require.NoError(t, err)

	// Falls back to OCI v2 catalog + tags + manifest and merges both tags onto one Digest.
	repos, degraded := reg.ListProjectRepos(t.Context(), projA)
	require.False(t, degraded)
	require.Len(t, repos, 1)
	require.Equal(t, "api", repos[0].ShortPath)
	require.Equal(t, int32(1), repos[0].ArtifactCount)
	require.Equal(t, []string{"latest", "v1"}, repos[0].LatestImage.Tags)
	require.Equal(t, int64(10000), repos[0].LatestImage.SizeBytes)

	// Missing repo in OCI v2 returns empty without degraded flag.
	missingImgs, missingDeg := reg.ListRepoImages(t.Context(), projA, projA+"/does-not-exist")
	require.False(t, missingDeg)
	require.Empty(t, missingImgs)

	// Total upstream 500 marks degraded=true gracefully.
	failAll = true
	_, degraded = reg.ListRepoImages(t.Context(), projA, projA+"/api")
	require.True(t, degraded)
}
