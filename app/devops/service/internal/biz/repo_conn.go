package biz

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/servora/crud"
)

var allowedProviders = []string{"forgejo", "github", "gitlab", "gitea", "generic"}

// RepoConnWriteInput carries normalized fields for creating a RepoConn and its optional Secret.
type RepoConnWriteInput struct {
	DisplayName   string
	RepoURL       string
	Provider      string
	ProviderURL   string
	Username      string
	Token         string
	WebhookSecret string
}

// RepoConnPatch carries explicit field updates resolved from UpdateRepoConn's FieldMask.
type RepoConnPatch struct {
	DisplayName   *string
	RepoURL       *string
	Provider      *string
	ProviderURL   *string
	Username      *string
	Token         *string
	WebhookSecret *string
}

// RepoConnRepo abstracts stateless Kubernetes storage of RepoConn CRs and managed credential Secrets.
type RepoConnRepo interface {
	CheckRepoConnWrite(ctx context.Context, name devopsv1.RepoConnName, repoURL string, creating bool) error
	CreateRepoConn(ctx context.Context, name devopsv1.RepoConnName, input RepoConnWriteInput) (*devopsv1.RepoConn, error)
	GetRepoConn(ctx context.Context, name devopsv1.RepoConnName) (*devopsv1.RepoConn, error)
	GetRepoConnCredentials(ctx context.Context, name devopsv1.RepoConnName) (*devopsv1.RepoConn, GitEndpoint, string, error)
	ListRepoConns(ctx context.Context, projectID string, query corecrud.ListQuery) (corecrud.ListResult[*devopsv1.RepoConn], error)
	UpdateRepoConn(ctx context.Context, name devopsv1.RepoConnName, expectedEtag string, patch RepoConnPatch) (*devopsv1.RepoConn, error)
	DeleteRepoConn(ctx context.Context, name devopsv1.RepoConnName, expectedEtag string, allowMissing bool) error
}

// RepoConnUsecase enforces RepoConn normalization, validation, and lifecycle rules.
type RepoConnUsecase struct {
	repo RepoConnRepo
	git  GitProvider
	cfg  *conf.Devops
}

// NewRepoConnUsecase constructs RepoConnUsecase.
func NewRepoConnUsecase(repo RepoConnRepo, git GitProvider, cfg *conf.Devops) (*RepoConnUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("devops repo connection usecase: repo is nil")
	}
	if git == nil {
		return nil, fmt.Errorf("devops repo connection usecase: git provider is nil")
	}
	normCfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &RepoConnUsecase{repo: repo, git: git, cfg: normCfg}, nil
}

// CreateRepoConn validates and creates a project-scoped RepoConn.
// When name.RepoConn is empty, it derives the connection ID from normalized repo_url path segments.
func (uc *RepoConnUsecase) CreateRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
	prepared corecrud.PreparedCreate[*devopsv1.RepoConn],
	autoSetupWebhook bool,
) (*devopsv1.RepoConn, error) {
	res := prepared.Resource()
	displayName, err := normalizeDisplayName(res.GetDisplayName())
	if err != nil {
		return nil, err
	}
	repoURL, err := NormalizeRepoURL(uc.cfg, res.GetRepoUrl())
	if err != nil {
		return nil, err
	}
	connID := strings.TrimSpace(name.RepoConn)
	if connID == "" {
		connID, err = DeriveRepoConnID(repoURL)
		if err != nil {
			return nil, err
		}
	}
	if err := ValidateResourceID(connID, "repo_conn"); err != nil {
		return nil, err
	}
	name = devopsv1.NewRepoConnName(name.Project, connID)
	if err := name.Validate(); err != nil {
		return nil, InvalidSpecf("invalid repo_conn name: %v", err)
	}
	provider, err := NormalizeProvider(uc.cfg, repoURL, res.GetProvider())
	if err != nil {
		return nil, err
	}
	providerURL, err := NormalizeProviderURL(uc.cfg, provider, repoURL, res.GetProviderUrl())
	if err != nil {
		return nil, err
	}

	input := RepoConnWriteInput{
		DisplayName:   displayName,
		RepoURL:       repoURL,
		Provider:      provider,
		ProviderURL:   providerURL,
		Username:      strings.TrimSpace(res.GetCredentials().GetUsername()),
		Token:         strings.TrimSpace(res.GetCredentials().GetToken()),
		WebhookSecret: strings.TrimSpace(res.GetWebhookSecret()),
	}

	if autoSetupWebhook {
		if err := uc.repo.CheckRepoConnWrite(ctx, name, input.RepoURL, true); err != nil {
			return nil, err
		}
		secret, err := uc.configureRemoteWebhook(ctx, GitEndpoint{
			Provider:    input.Provider,
			ProviderURL: input.ProviderURL,
			RepoURL:     input.RepoURL,
			Username:    input.Username,
			Token:       input.Token,
		}, input.WebhookSecret)
		if err != nil {
			return nil, err
		}
		input.WebhookSecret = secret
	}

	return uc.repo.CreateRepoConn(ctx, name, input)
}

// GetRepoConn reads one project-scoped RepoConn.
func (uc *RepoConnUsecase) GetRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
) (*devopsv1.RepoConn, error) {
	return uc.repo.GetRepoConn(ctx, name)
}

// ListRepoConns paginates RepoConns under a project.
func (uc *RepoConnUsecase) ListRepoConns(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.RepoConn], error) {
	return uc.repo.ListRepoConns(ctx, projectID, query)
}

// UpdateRepoConn applies partial spec or credential updates with ETag concurrency control.
func (uc *RepoConnUsecase) UpdateRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
	prepared corecrud.PreparedUpdate[*devopsv1.RepoConn],
	autoSetupWebhook bool,
) (*devopsv1.RepoConn, error) {
	current, currentEP, existingWebhookSecret, err := uc.repo.GetRepoConnCredentials(ctx, name)
	if err != nil {
		return nil, err
	}
	if expected := prepared.Etag(); expected != "" && current.GetEtag() != expected {
		return nil, ErrEtagMismatch
	}

	res := prepared.Resource()
	var patch RepoConnPatch

	effectiveRepoURL := current.GetRepoUrl()
	if prepared.Has(devopsv1.RepoConnFields.RepoUrl) {
		normalizedURL, normErr := NormalizeRepoURL(uc.cfg, res.GetRepoUrl())
		if normErr != nil {
			return nil, normErr
		}
		effectiveRepoURL = normalizedURL
		patch.RepoURL = &normalizedURL
	}

	if prepared.Has(devopsv1.RepoConnFields.DisplayName) {
		dn, dnErr := normalizeDisplayName(res.GetDisplayName())
		if dnErr != nil {
			return nil, dnErr
		}
		patch.DisplayName = &dn
	}

	effectiveProvider := current.GetProvider()
	if prepared.Has(devopsv1.RepoConnFields.Provider) {
		p, pErr := NormalizeProvider(uc.cfg, effectiveRepoURL, res.GetProvider())
		if pErr != nil {
			return nil, pErr
		}
		effectiveProvider = p
		patch.Provider = &p
	} else if patch.RepoURL != nil && effectiveProvider == "" {
		p, pErr := NormalizeProvider(uc.cfg, effectiveRepoURL, "")
		if pErr != nil {
			return nil, pErr
		}
		effectiveProvider = p
		patch.Provider = &p
	}

	effectiveProviderURL := current.GetProviderUrl()
	if prepared.Has(devopsv1.RepoConnFields.ProviderUrl) {
		pu, puErr := NormalizeProviderURL(uc.cfg, effectiveProvider, effectiveRepoURL, res.GetProviderUrl())
		if puErr != nil {
			return nil, puErr
		}
		effectiveProviderURL = pu
		patch.ProviderURL = &pu
	}

	effectiveUsername := currentEP.Username
	if prepared.Has(devopsv1.RepoConnUpdateFields.CredentialsUsername) {
		u := strings.TrimSpace(res.GetCredentials().GetUsername())
		effectiveUsername = u
		patch.Username = &u
	}
	effectiveToken := currentEP.Token
	if prepared.Has(devopsv1.RepoConnUpdateFields.CredentialsToken) {
		t := strings.TrimSpace(res.GetCredentials().GetToken())
		effectiveToken = t
		patch.Token = &t
	}
	effectiveWebhookSecret := existingWebhookSecret
	if prepared.Has(devopsv1.RepoConnUpdateFields.WebhookSecret) {
		ws := strings.TrimSpace(res.GetWebhookSecret())
		effectiveWebhookSecret = ws
		patch.WebhookSecret = &ws
	}

	if autoSetupWebhook || effectiveRepoURL != current.GetRepoUrl() {
		if err := uc.repo.CheckRepoConnWrite(ctx, name, effectiveRepoURL, false); err != nil {
			return nil, err
		}
	}

	// A saved endpoint is also used later by discovery, PaC and Git reads, even when
	// this request doesn't sync a hook. Never move its credentials by omission.
	changed := effectiveRepoURL != current.GetRepoUrl() || effectiveProvider != current.GetProvider()
	if !changed && effectiveProviderURL != current.GetProviderUrl() {
		oldBase, err := uc.credentialBaseURL(current.GetProvider(), current.GetRepoUrl(), current.GetProviderUrl())
		if err != nil {
			return nil, err
		}
		newBase, err := uc.credentialBaseURL(effectiveProvider, effectiveRepoURL, effectiveProviderURL)
		if err != nil {
			return nil, err
		}
		changed = oldBase != newBase
	}
	if changed {
		if (currentEP.Token != "" && patch.Token == nil) || (currentEP.Username != "" && patch.Username == nil) {
			return nil, InvalidSpecf("changing the repository or provider requires new or explicitly cleared credentials")
		}
		if existingWebhookSecret != "" && patch.WebhookSecret == nil {
			if !autoSetupWebhook {
				return nil, InvalidSpecf("changing the repository or provider requires a new or explicitly cleared webhook_secret")
			}
			effectiveWebhookSecret = "" // Generate a new secret for the new endpoint.
		}
	}

	if autoSetupWebhook {
		secret, hookErr := uc.configureRemoteWebhook(ctx, GitEndpoint{
			Provider:    effectiveProvider,
			ProviderURL: effectiveProviderURL,
			RepoURL:     effectiveRepoURL,
			Username:    effectiveUsername,
			Token:       effectiveToken,
		}, effectiveWebhookSecret)
		if hookErr != nil {
			return nil, hookErr
		}
		if secret != existingWebhookSecret || patch.WebhookSecret != nil {
			patch.WebhookSecret = &secret
		}
	}

	return uc.repo.UpdateRepoConn(ctx, name, current.GetEtag(), patch)
}

// credentialBaseURL mirrors Git API routing: a missing provider_url on an
// existing connection means the repository origin, not the provider's SaaS host.
func (uc *RepoConnUsecase) credentialBaseURL(provider, repoURL, providerURL string) (string, error) {
	if strings.TrimSpace(providerURL) == "" {
		repo, err := url.Parse(repoURL)
		if err != nil || repo.Host == "" {
			return "", InvalidSpecf("invalid stored repository origin")
		}
		providerURL = repo.Scheme + "://" + repo.Host
	}
	return NormalizeProviderURL(uc.cfg, provider, repoURL, providerURL)
}

// DiscoverRepos lists user and organization repositories accessible to the provided or stored token.
func (uc *RepoConnUsecase) DiscoverRepos(
	ctx context.Context,
	projectID string,
	provider, providerURL, token, repoConnID, query string,
) ([]*devopsv1.DiscoveredRepo, error) {
	ep := GitEndpoint{
		Provider:    strings.ToLower(strings.TrimSpace(provider)),
		ProviderURL: strings.TrimSpace(providerURL),
		Token:       strings.TrimSpace(token),
	}
	if ep.ProviderURL != "" {
		normalized, err := NormalizeProviderURL(uc.cfg, ep.Provider, "", ep.ProviderURL)
		if err != nil {
			return nil, err
		}
		ep.ProviderURL = normalized
	}

	if connID := strings.TrimSpace(repoConnID); connID != "" {
		if err := ValidateResourceID(connID, "repo_conn"); err != nil {
			return nil, err
		}
		name := devopsv1.NewRepoConnName(projectID, connID)
		if ep.Token == "" {
			_, stored, _, err := uc.repo.GetRepoConnCredentials(ctx, name)
			if err != nil {
				return nil, err
			}
			storedProvider, err := NormalizeProvider(uc.cfg, stored.RepoURL, stored.Provider)
			if err != nil {
				return nil, err
			}
			if ep.Provider != "" && ep.Provider != storedProvider {
				return nil, InvalidSpecf("a stored token cannot be used with a different provider")
			}
			base, err := uc.credentialBaseURL(storedProvider, stored.RepoURL, stored.ProviderURL)
			if err != nil {
				return nil, err
			}
			if ep.ProviderURL != "" && ep.ProviderURL != base {
				return nil, InvalidSpecf("a stored token cannot be used with a different provider_url")
			}
			ep.Provider, ep.ProviderURL, ep.Token = storedProvider, base, stored.Token
		} else if ep.Provider == "" || ep.ProviderURL == "" {
			// A new token can target a different provider. Only inherit a missing
			// API base when the user is still editing the same provider.
			current, err := uc.repo.GetRepoConn(ctx, name)
			if err != nil {
				return nil, err
			}
			if ep.Provider == "" {
				ep.Provider = current.GetProvider()
			}
			if ep.ProviderURL == "" && ep.Provider == current.GetProvider() {
				ep.ProviderURL, err = uc.credentialBaseURL(ep.Provider, current.GetRepoUrl(), current.GetProviderUrl())
				if err != nil {
					return nil, err
				}
			}
		}
	}

	if ep.Provider == "" {
		ep.Provider = "forgejo"
	}
	if !slices.Contains(allowedProviders, ep.Provider) {
		return nil, InvalidSpecf("provider %q must be one of %s", ep.Provider, strings.Join(allowedProviders, ", "))
	}
	if ep.Provider == "generic" {
		return nil, fmt.Errorf("%w: generic provider does not support repository listing", ErrWebhookUnsupported)
	}
	if ep.ProviderURL == "" && ep.Provider == "forgejo" {
		ep.ProviderURL = strings.TrimRight(uc.cfg.GetForgejoPublicUrl(), "/")
	}
	if ep.Token == "" {
		return nil, fmt.Errorf("%w: access token is required to discover repositories", ErrGitAuthFailed)
	}

	return uc.git.ListAccessibleRepos(ctx, ep, query)
}

// SetupRepoWebhook idempotently creates or updates the remote Git PaC webhook for an existing RepoConn.
func (uc *RepoConnUsecase) SetupRepoWebhook(
	ctx context.Context,
	name devopsv1.RepoConnName,
) (*devopsv1.RepoConn, error) {
	current, ep, existingSecret, err := uc.repo.GetRepoConnCredentials(ctx, name)
	if err != nil {
		return nil, err
	}
	if err := uc.repo.CheckRepoConnWrite(ctx, name, ep.RepoURL, false); err != nil {
		return nil, err
	}
	secret, err := uc.configureRemoteWebhook(ctx, ep, existingSecret)
	if err != nil {
		return nil, err
	}
	if secret == existingSecret {
		return current, nil
	}
	return uc.repo.UpdateRepoConn(ctx, name, current.GetEtag(), RepoConnPatch{WebhookSecret: &secret})
}

func (uc *RepoConnUsecase) configureRemoteWebhook(
	ctx context.Context,
	ep GitEndpoint,
	existingSecret string,
) (string, error) {
	if strings.EqualFold(strings.TrimSpace(ep.Provider), "generic") || strings.TrimSpace(ep.Provider) == "" {
		return "", fmt.Errorf("%w: 通用 Git 连接不支持自动配置 Webhook", ErrWebhookUnsupported)
	}
	if strings.TrimSpace(ep.Token) == "" {
		return "", fmt.Errorf("%w: 自动配置 Webhook 需要填写具备仓库管理权限的访问令牌", ErrGitAuthFailed)
	}
	targetURL, ok := ResolveWebhookTargetURL(uc.cfg, ep.RepoURL)
	if !ok {
		return "", fmt.Errorf("%w: 外部 Git 仓库尚未配置公网可访问的 PaC Webhook 地址（pac_public_webhook_url）", ErrWebhookUnsupported)
	}
	secret := strings.TrimSpace(existingSecret)
	if secret == "" {
		var err error
		secret, err = generateWebhookSecret()
		if err != nil {
			return "", err
		}
	}
	if err := uc.git.EnsureWebhook(ctx, ep, targetURL, secret); err != nil {
		return "", err
	}
	return secret, nil
}

// ResolveWebhookTargetURL returns the PaC webhook endpoint reachable by the repository's Git host.
func ResolveWebhookTargetURL(cfg *conf.Devops, repoURL string) (string, bool) {
	forgejoHost := strings.ToLower(ForgejoHost(cfg))
	repoHost := strings.ToLower(extractHost(repoURL))
	if forgejoHost != "" && repoHost == forgejoHost {
		target := strings.TrimSpace(cfg.GetPacWebhookUrl())
		return target, target != ""
	}
	publicURL := strings.TrimSpace(cfg.GetPacPublicWebhookUrl())
	return publicURL, publicURL != ""
}

func generateWebhookSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate webhook secret: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// DeleteRepoConn removes an unreferenced RepoConn.
func (uc *RepoConnUsecase) DeleteRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
	etag string,
	allowMissing bool,
) error {
	return uc.repo.DeleteRepoConn(ctx, name, etag, allowMissing)
}

// NormalizeRepoURL expands built-in Forgejo "owner/repo" shorthand and validates HTTP/HTTPS Git URLs.
func NormalizeRepoURL(cfg *conf.Devops, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", InvalidSpecf("repo_url is required")
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "ssh://") || strings.HasPrefix(trimmed, "git@") {
		return "", InvalidSpecf("repo_url must use http:// or https:// (SSH URLs are not supported)")
	}

	if !strings.Contains(trimmed, "://") {
		if strings.ContainsAny(trimmed, " \t\r\n@:?#") {
			return "", InvalidSpecf("repo_url %q must be a valid https:// URL or built-in Forgejo owner/repo shorthand", raw)
		}
		shorthand := strings.Trim(trimmed, "/")
		shorthand = trimGitSuffix(shorthand)
		parts := strings.Split(shorthand, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" || parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
			return "", InvalidSpecf("repo_url shorthand %q must be in owner/repo format", raw)
		}
		trimmed = strings.TrimRight(cfg.GetForgejoPublicUrl(), "/") + "/" + parts[0] + "/" + parts[1]
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", InvalidSpecf("invalid repo_url %q: %v", raw, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", InvalidSpecf("repo_url scheme %q is not supported; use http or https", parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", InvalidSpecf("repo_url %q must include a host", raw)
	}
	if parsed.User != nil {
		return "", InvalidSpecf("repo_url must not embed credentials; pass username and token fields instead")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", InvalidSpecf("repo_url must not contain query parameters or fragments")
	}

	cleanPath := strings.TrimRight(parsed.Path, "/")
	cleanPath = trimGitSuffix(cleanPath)
	segments := strings.Split(strings.TrimPrefix(cleanPath, "/"), "/")
	if len(segments) < 2 {
		return "", InvalidSpecf("repo_url %q must include repository owner and name path", raw)
	}
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", InvalidSpecf("repo_url %q contains invalid path segment", raw)
		}
	}

	return (&url.URL{Scheme: scheme, Host: strings.ToLower(parsed.Host), Path: cleanPath}).String(), nil
}

// NormalizeProvider validates explicit provider types or infers one from repoURL host.
func NormalizeProvider(cfg *conf.Devops, repoURL, explicit string) (string, error) {
	provider := strings.ToLower(strings.TrimSpace(explicit))
	if provider != "" {
		if !slices.Contains(allowedProviders, provider) {
			return "", InvalidSpecf("provider %q must be one of %s", explicit, strings.Join(allowedProviders, ", "))
		}
		return provider, nil
	}

	parsed, err := url.Parse(repoURL)
	if err != nil {
		return "generic", nil
	}
	host := strings.ToLower(parsed.Host)
	switch {
	case host == strings.ToLower(ForgejoHost(cfg)):
		return "forgejo", nil
	case host == "github.com":
		return "github", nil
	case host == "gitlab.com":
		return "gitlab", nil
	default:
		return "generic", nil
	}
}

// NormalizeProviderURL validates an optional self-hosted provider base URL or fills the built-in Forgejo URL.
func NormalizeProviderURL(cfg *conf.Devops, provider, repoURL, explicit string) (string, error) {
	trimmed := strings.TrimSpace(explicit)
	if trimmed == "" {
		if provider == "forgejo" && strings.EqualFold(extractHost(repoURL), ForgejoHost(cfg)) {
			return strings.TrimRight(cfg.GetForgejoPublicUrl(), "/"), nil
		}
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", InvalidSpecf("invalid provider_url %q: %v", explicit, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return "", InvalidSpecf("provider_url %q must be a valid http(s) URL", explicit)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", InvalidSpecf("provider_url must not contain credentials, query, or fragment")
	}
	return (&url.URL{Scheme: scheme, Host: strings.ToLower(parsed.Host), Path: strings.TrimRight(parsed.Path, "/")}).String(), nil
}

func normalizeDisplayName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if utf8.RuneCountInString(trimmed) > 64 {
		return "", InvalidSpecf("display_name must be at most 64 characters")
	}
	return trimmed, nil
}

func trimGitSuffix(s string) string {
	if len(s) >= 4 && strings.EqualFold(s[len(s)-4:], ".git") {
		return s[:len(s)-4]
	}
	return s
}

// DeriveRepoConnID derives a DNS-safe connection ID from normalized repoURL path segments
// by joining owner/group and repository segments with hyphens (e.g. "horonlee/hello-app" -> "horonlee-hello-app").
func DeriveRepoConnID(normalizedRepoURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(normalizedRepoURL))
	if err != nil {
		return "", InvalidSpecf("cannot derive repo_conn_id from %q: %v", normalizedRepoURL, err)
	}
	cleanPath := trimGitSuffix(strings.Trim(parsed.Path, "/"))
	if cleanPath == "" {
		return "", InvalidSpecf("cannot derive repo_conn_id from %q", normalizedRepoURL)
	}

	var b strings.Builder
	prevHyphen := false
	for _, r := range strings.ToLower(cleanPath) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevHyphen = false
		} else if !prevHyphen && b.Len() > 0 {
			b.WriteByte('-')
			prevHyphen = true
		}
	}

	slug := strings.Trim(b.String(), "-")
	if slug != "" && slug[0] >= '0' && slug[0] <= '9' {
		slug = "repo-" + slug
	}
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	if err := ValidateResourceID(slug, "repo_conn"); err != nil {
		return "", InvalidSpecf("cannot derive valid repo_conn_id from %q; specify repo_conn_id explicitly", normalizedRepoURL)
	}
	return slug, nil
}
