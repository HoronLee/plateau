package data

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/security/safehttp"
)

const (
	gitHTTPTimeout      = 10 * time.Second
	maxGitResponseBytes = 4 << 20 // 4 MiB
	maxTektonFiles      = 50
	tektonDirName       = ".tekton"
)

type gitDriver interface {
	listAccessibleRepos(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint) ([]*devopsv1.DiscoveredRepo, error)
	ensureWebhook(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, targetURL, secret string) error
	readTektonFiles(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, ref string) (*biz.RepoTektonSnapshot, error)
	readTektonFile(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, fileName, ref string) (*biz.RepoTektonSnapshot, *biz.RawTektonFile, error)
}

type gitCallTarget struct {
	client     *http.Client
	baseURL    string
	publicBase string
}

type gitProvider struct {
	cfg            *conf.Devops
	internalClient *http.Client
	externalClient *http.Client
}

// NewGitProvider constructs the multi-provider Git API client with built-in Forgejo internal routing
// and SSRF-hardened safehttp for all external hosts.
func NewGitProvider(d *Data) (biz.GitProvider, error) {
	if d == nil {
		return nil, fmt.Errorf("devops git provider: data is nil")
	}
	extClient, err := safehttp.NewClient(
		safehttp.WithTimeout(gitHTTPTimeout),
		safehttp.WithAllowFakeIP(true),
	)
	if err != nil {
		return nil, fmt.Errorf("devops git provider: init safehttp client: %w", err)
	}
	return &gitProvider{
		cfg: d.cfg,
		internalClient: &http.Client{
			Timeout: gitHTTPTimeout,
		},
		externalClient: extClient,
	}, nil
}

func (p *gitProvider) ListAccessibleRepos(ctx context.Context, ep biz.GitEndpoint, query string) ([]*devopsv1.DiscoveredRepo, error) {
	driver, err := p.driverFor(ep.Provider)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ep.Token) == "" {
		return nil, fmt.Errorf("%w: access token is required to list repositories", biz.ErrGitAuthFailed)
	}
	target, err := p.resolveTarget(ep)
	if err != nil {
		return nil, err
	}
	repos, err := driver.listAccessibleRepos(ctx, target, ep)
	if err != nil {
		return nil, err
	}
	return filterDiscoveredRepos(repos, query), nil
}

func (p *gitProvider) EnsureWebhook(ctx context.Context, ep biz.GitEndpoint, targetURL, secret string) error {
	provider := strings.ToLower(strings.TrimSpace(ep.Provider))
	if provider == "generic" || provider == "" {
		return fmt.Errorf("%w: provider %q does not support automatic webhook setup", biz.ErrWebhookUnsupported, ep.Provider)
	}
	driver, err := p.driverFor(provider)
	if err != nil {
		return fmt.Errorf("%w: %v", biz.ErrWebhookUnsupported, err)
	}
	if strings.TrimSpace(ep.Token) == "" {
		return fmt.Errorf("%w: access token is required to configure repository webhook", biz.ErrGitAuthFailed)
	}
	target, err := p.resolveTarget(ep)
	if err != nil {
		return err
	}
	return driver.ensureWebhook(ctx, target, ep, strings.TrimSpace(targetURL), secret)
}

func (p *gitProvider) ReadTektonFiles(ctx context.Context, ep biz.GitEndpoint, ref string) (*biz.RepoTektonSnapshot, error) {
	provider := strings.ToLower(strings.TrimSpace(ep.Provider))
	if provider == "generic" || provider == "" {
		return &biz.RepoTektonSnapshot{
			DirState:   devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_UNSUPPORTED_PROVIDER,
			DirMessage: "通用 Git 仓库不支持远端列举 .tekton/ 目录",
		}, nil
	}
	driver, err := p.driverFor(provider)
	if err != nil {
		return &biz.RepoTektonSnapshot{
			DirState:   devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_UNSUPPORTED_PROVIDER,
			DirMessage: err.Error(),
		}, nil
	}
	target, err := p.resolveTarget(ep)
	if err != nil {
		return nil, err
	}
	return driver.readTektonFiles(ctx, target, ep, strings.TrimSpace(ref))
}

func (p *gitProvider) ReadTektonFile(ctx context.Context, ep biz.GitEndpoint, fileName, ref string) (*biz.RepoTektonSnapshot, *biz.RawTektonFile, error) {
	provider := strings.ToLower(strings.TrimSpace(ep.Provider))
	if provider == "generic" || provider == "" {
		return nil, nil, fmt.Errorf("%w: generic provider does not support remote .tekton/ inspection", biz.ErrGitProviderUnsupported)
	}
	driver, err := p.driverFor(provider)
	if err != nil {
		return nil, nil, err
	}
	cleanName := path.Base(strings.TrimSpace(fileName))
	if !isTektonYAMLFile(cleanName) || cleanName != strings.TrimSpace(fileName) {
		return nil, nil, biz.InvalidSpecf("invalid pipeline file name %q", fileName)
	}
	target, err := p.resolveTarget(ep)
	if err != nil {
		return nil, nil, err
	}
	return driver.readTektonFile(ctx, target, ep, cleanName, strings.TrimSpace(ref))
}

func (p *gitProvider) driverFor(provider string) (gitDriver, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "forgejo", "gitea":
		return giteaDriver{}, nil
	case "github":
		return githubDriver{}, nil
	case "gitlab":
		return gitlabDriver{}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported git provider %q", biz.ErrGitProviderUnsupported, provider)
	}
}

func (p *gitProvider) resolveTarget(ep biz.GitEndpoint) (gitCallTarget, error) {
	provider := strings.ToLower(strings.TrimSpace(ep.Provider))
	rawBase := strings.TrimRight(strings.TrimSpace(ep.ProviderURL), "/")
	if rawBase == "" && strings.TrimSpace(ep.RepoURL) != "" {
		if parsed, err := url.Parse(ep.RepoURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			rawBase = strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
		}
	}
	if rawBase == "" {
		switch provider {
		case "forgejo":
			rawBase = strings.TrimRight(p.cfg.GetForgejoPublicUrl(), "/")
		case "github":
			rawBase = "https://github.com"
		case "gitlab":
			rawBase = "https://gitlab.com"
		default:
			return gitCallTarget{}, biz.InvalidSpecf("provider_url is required for provider %q", provider)
		}
	}

	parsed, err := url.Parse(rawBase)
	if err != nil || parsed.Host == "" {
		return gitCallTarget{}, biz.InvalidSpecf("invalid git provider base url %q", rawBase)
	}

	forgejoHost := strings.ToLower(biz.ForgejoHost(p.cfg))
	if forgejoHost != "" && strings.EqualFold(parsed.Host, forgejoHost) {
		internalBase := strings.TrimRight(p.cfg.GetForgejoInternalUrl(), "/")
		publicBase := strings.TrimRight(p.cfg.GetForgejoPublicUrl(), "/")
		return gitCallTarget{
			client:     p.internalClient,
			baseURL:    internalBase,
			publicBase: publicBase,
		}, nil
	}

	return gitCallTarget{
		client:     p.externalClient,
		baseURL:    rawBase,
		publicBase: rawBase,
	}, nil
}

func (t gitCallTarget) normalizePublicURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || t.publicBase == "" || t.baseURL == "" || strings.EqualFold(t.baseURL, t.publicBase) {
		return trimmed
	}
	if strings.HasPrefix(trimmed, t.baseURL) {
		return t.publicBase + strings.TrimPrefix(trimmed, t.baseURL)
	}
	return trimmed
}

func doGitJSON(
	ctx context.Context,
	client *http.Client,
	method, rawURL string,
	headers map[string]string,
	reqBody any,
	out any,
) error {
	var bodyReader io.Reader
	if reqBody != nil {
		payload, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal git request body: %w", err)
		}
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
	if err != nil {
		return fmt.Errorf("%w: build request: %v", biz.ErrGitUpstreamUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %v", biz.ErrGitUpstreamUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, readErr := safehttp.ReadBounded(resp.Body, maxGitResponseBytes)
	if readErr != nil {
		return fmt.Errorf("%w: read response: %v", biz.ErrGitUpstreamUnavailable, readErr)
	}

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if out == nil || len(bytes.TrimSpace(data)) == 0 {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%w: decode response json: %v", biz.ErrGitUpstreamUnavailable, err)
		}
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &biz.GitUpstreamError{Kind: biz.ErrGitAuthFailed, Status: resp.StatusCode, Detail: providerErrorMessage(data)}
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: upstream returned HTTP 404", biz.ErrNotFound)
	default:
		return &biz.GitUpstreamError{Kind: biz.ErrGitUpstreamUnavailable, Status: resp.StatusCode, Detail: providerErrorMessage(data)}
	}
}

// providerErrorMessage extracts the human-readable reason from Forgejo/Gitea, GitHub, and GitLab error bodies.
func providerErrorMessage(body []byte) string {
	const maxRunes = 300
	var payload map[string]any
	msg := ""
	if err := json.Unmarshal(body, &payload); err == nil {
		for _, key := range []string{"message", "error_description", "error"} {
			if v, ok := payload[key].(string); ok && strings.TrimSpace(v) != "" {
				msg = strings.TrimSpace(v)
				break
			}
		}
	} else {
		msg = strings.TrimSpace(string(body))
	}
	if runes := []rune(msg); len(runes) > maxRunes {
		msg = string(runes[:maxRunes])
	}
	return msg
}

func parseRepoPath(repoURL string) (owner, repo, fullPath string, err error) {
	parsed, parseErr := url.Parse(strings.TrimSpace(repoURL))
	if parseErr != nil {
		return "", "", "", biz.InvalidSpecf("invalid repo_url %q: %v", repoURL, parseErr)
	}
	trimmed := strings.Trim(parsed.Path, "/")
	if len(trimmed) >= 4 && strings.EqualFold(trimmed[len(trimmed)-4:], ".git") {
		trimmed = trimmed[:len(trimmed)-4]
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) < 2 {
		return "", "", "", biz.InvalidSpecf("repo_url %q must include owner and repository name", repoURL)
	}
	return parts[0], parts[len(parts)-1], strings.Join(parts, "/"), nil
}

// Providers return 404 both for an absent directory and for an unknown ref.
// Only probe the root when repository metadata hasn't already identified the ref.
func missingTektonDirectory(ctx context.Context, client *http.Client, rootURL string, headers map[string]string, snap *biz.RepoTektonSnapshot) (*biz.RepoTektonSnapshot, error) {
	if snap.ResolvedRef != snap.DefaultBranch {
		err := doGitJSON(ctx, client, http.MethodGet, rootURL, headers, nil, nil)
		if errors.Is(err, biz.ErrNotFound) {
			snap.DirState = devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_UNREACHABLE
			snap.DirMessage = fmt.Sprintf("找不到分支、标签或提交「%s」，请检查引用。", snap.ResolvedRef)
			snap.ResolvedRef = ""
			return snap, nil
		}
		if err != nil {
			return nil, err
		}
	}
	snap.DirState = devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_MISSING
	snap.DirMessage = "仓库尚未包含 .tekton/ 目录"
	return snap, nil
}

func isTektonYAMLFile(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.HasPrefix(trimmed, ".") || strings.Contains(trimmed, "/") {
		return false
	}
	lower := strings.ToLower(trimmed)
	return strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml")
}

func decodeBase64Content(raw string) (string, error) {
	cleaned := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(raw), "\n", ""), "\r", "")
	if cleaned == "" {
		return "", nil
	}
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return "", fmt.Errorf("decode base64 file content: %w", err)
	}
	return string(decoded), nil
}

func filterDiscoveredRepos(repos []*devopsv1.DiscoveredRepo, query string) []*devopsv1.DiscoveredRepo {
	term := strings.ToLower(strings.TrimSpace(query))
	out := make([]*devopsv1.DiscoveredRepo, 0, len(repos))
	for _, r := range repos {
		if r == nil {
			continue
		}
		if term != "" &&
			!strings.Contains(strings.ToLower(r.GetFullName()), term) &&
			!strings.Contains(strings.ToLower(r.GetDisplayName()), term) &&
			!strings.Contains(strings.ToLower(r.GetOwnerName()), term) {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *devopsv1.DiscoveredRepo) int {
		return strings.Compare(strings.ToLower(a.GetFullName()), strings.ToLower(b.GetFullName()))
	})
	return out
}

func stripGitSuffixURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if len(trimmed) >= 4 && strings.EqualFold(trimmed[len(trimmed)-4:], ".git") {
		return trimmed[:len(trimmed)-4]
	}
	return trimmed
}
