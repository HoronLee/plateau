package biz

import (
	"context"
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

// RepoConnectionWriteInput carries normalized fields for creating a RepoConnection and its optional Secret.
type RepoConnectionWriteInput struct {
	DisplayName   string
	RepoURL       string
	Provider      string
	ProviderURL   string
	Username      string
	Token         string
	WebhookSecret string
}

// RepoConnectionPatch carries explicit field updates resolved from UpdateRepoConnection's FieldMask.
type RepoConnectionPatch struct {
	DisplayName   *string
	RepoURL       *string
	Provider      *string
	ProviderURL   *string
	Username      *string
	Token         *string
	WebhookSecret *string
}

// RepoConnectionRepo abstracts stateless Kubernetes storage of RepoConnection CRs and managed credential Secrets.
type RepoConnectionRepo interface {
	CreateRepoConnection(ctx context.Context, name devopsv1.RepoConnectionName, input RepoConnectionWriteInput) (*devopsv1.RepoConnection, error)
	GetRepoConnection(ctx context.Context, name devopsv1.RepoConnectionName) (*devopsv1.RepoConnection, error)
	ListRepoConnections(ctx context.Context, projectID string, query corecrud.ListQuery) (corecrud.ListResult[*devopsv1.RepoConnection], error)
	UpdateRepoConnection(ctx context.Context, name devopsv1.RepoConnectionName, expectedEtag string, patch RepoConnectionPatch) (*devopsv1.RepoConnection, error)
	DeleteRepoConnection(ctx context.Context, name devopsv1.RepoConnectionName, expectedEtag string, allowMissing bool) error
}

// RepoConnectionUsecase enforces RepoConnection normalization, validation, and lifecycle rules.
type RepoConnectionUsecase struct {
	repo RepoConnectionRepo
	cfg  *conf.Devops
}

// NewRepoConnectionUsecase constructs RepoConnectionUsecase.
func NewRepoConnectionUsecase(repo RepoConnectionRepo, cfg *conf.Devops) (*RepoConnectionUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("devops repo connection usecase: repo is nil")
	}
	normCfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &RepoConnectionUsecase{repo: repo, cfg: normCfg}, nil
}

// CreateRepoConnection validates and creates a project-scoped RepoConnection.
// When name.RepoConnection is empty, it derives the connection ID from normalized repo_url path segments.
func (uc *RepoConnectionUsecase) CreateRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
	prepared corecrud.PreparedCreate[*devopsv1.RepoConnection],
) (*devopsv1.RepoConnection, error) {
	res := prepared.Resource()
	displayName, err := normalizeDisplayName(res.GetDisplayName())
	if err != nil {
		return nil, err
	}
	repoURL, err := NormalizeRepoURL(uc.cfg, res.GetRepoUrl())
	if err != nil {
		return nil, err
	}
	connID := strings.TrimSpace(name.RepoConnection)
	if connID == "" {
		connID, err = DeriveRepoConnectionID(repoURL)
		if err != nil {
			return nil, err
		}
	}
	if err := ValidateResourceID(connID, "repo_connection"); err != nil {
		return nil, err
	}
	name = devopsv1.NewRepoConnectionName(name.Project, connID)
	if err := name.Validate(); err != nil {
		return nil, InvalidSpecf("invalid repo_connection name: %v", err)
	}
	provider, err := NormalizeProvider(uc.cfg, repoURL, res.GetProvider())
	if err != nil {
		return nil, err
	}
	providerURL, err := NormalizeProviderURL(uc.cfg, provider, repoURL, res.GetProviderUrl())
	if err != nil {
		return nil, err
	}

	input := RepoConnectionWriteInput{
		DisplayName:   displayName,
		RepoURL:       repoURL,
		Provider:      provider,
		ProviderURL:   providerURL,
		Username:      strings.TrimSpace(res.GetCredentials().GetUsername()),
		Token:         strings.TrimSpace(res.GetCredentials().GetToken()),
		WebhookSecret: strings.TrimSpace(res.GetWebhookSecret()),
	}
	return uc.repo.CreateRepoConnection(ctx, name, input)
}

// GetRepoConnection reads one project-scoped RepoConnection.
func (uc *RepoConnectionUsecase) GetRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
) (*devopsv1.RepoConnection, error) {
	return uc.repo.GetRepoConnection(ctx, name)
}

// ListRepoConnections paginates RepoConnections under a project.
func (uc *RepoConnectionUsecase) ListRepoConnections(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.RepoConnection], error) {
	return uc.repo.ListRepoConnections(ctx, projectID, query)
}

// UpdateRepoConnection applies partial spec or credential updates with ETag concurrency control.
func (uc *RepoConnectionUsecase) UpdateRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
	prepared corecrud.PreparedUpdate[*devopsv1.RepoConnection],
) (*devopsv1.RepoConnection, error) {
	current, err := uc.repo.GetRepoConnection(ctx, name)
	if err != nil {
		return nil, err
	}
	if expected := prepared.Etag(); expected != "" && current.GetEtag() != expected {
		return nil, ErrEtagMismatch
	}

	res := prepared.Resource()
	var patch RepoConnectionPatch

	effectiveRepoURL := current.GetRepoUrl()
	if prepared.Has(devopsv1.RepoConnectionFields.RepoUrl) {
		normalizedURL, normErr := NormalizeRepoURL(uc.cfg, res.GetRepoUrl())
		if normErr != nil {
			return nil, normErr
		}
		effectiveRepoURL = normalizedURL
		patch.RepoURL = &normalizedURL
	}

	if prepared.Has(devopsv1.RepoConnectionFields.DisplayName) {
		dn, dnErr := normalizeDisplayName(res.GetDisplayName())
		if dnErr != nil {
			return nil, dnErr
		}
		patch.DisplayName = &dn
	}

	effectiveProvider := current.GetProvider()
	if prepared.Has(devopsv1.RepoConnectionFields.Provider) {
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

	if prepared.Has(devopsv1.RepoConnectionFields.ProviderUrl) {
		pu, puErr := NormalizeProviderURL(uc.cfg, effectiveProvider, effectiveRepoURL, res.GetProviderUrl())
		if puErr != nil {
			return nil, puErr
		}
		patch.ProviderURL = &pu
	}

	if prepared.Has(devopsv1.RepoConnectionUpdateFields.CredentialsUsername) {
		u := strings.TrimSpace(res.GetCredentials().GetUsername())
		patch.Username = &u
	}
	if prepared.Has(devopsv1.RepoConnectionUpdateFields.CredentialsToken) {
		t := strings.TrimSpace(res.GetCredentials().GetToken())
		patch.Token = &t
	}
	if prepared.Has(devopsv1.RepoConnectionUpdateFields.WebhookSecret) {
		ws := strings.TrimSpace(res.GetWebhookSecret())
		patch.WebhookSecret = &ws
	}

	return uc.repo.UpdateRepoConnection(ctx, name, current.GetEtag(), patch)
}

// DeleteRepoConnection removes an unreferenced RepoConnection.
func (uc *RepoConnectionUsecase) DeleteRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
	etag string,
	allowMissing bool,
) error {
	return uc.repo.DeleteRepoConnection(ctx, name, etag, allowMissing)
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

	return scheme + "://" + strings.ToLower(parsed.Host) + "/" + strings.Join(segments, "/"), nil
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
	trimmed := strings.TrimRight(strings.TrimSpace(explicit), "/")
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
	return scheme + "://" + strings.ToLower(parsed.Host) + strings.TrimRight(parsed.Path, "/"), nil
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

// DeriveRepoConnectionID derives a DNS-safe connection ID from normalized repoURL path segments
// by joining owner/group and repository segments with hyphens (e.g. "horonlee/hello-app" -> "horonlee-hello-app").
func DeriveRepoConnectionID(normalizedRepoURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(normalizedRepoURL))
	if err != nil {
		return "", InvalidSpecf("cannot derive repo_connection_id from %q: %v", normalizedRepoURL, err)
	}
	cleanPath := trimGitSuffix(strings.Trim(parsed.Path, "/"))
	if cleanPath == "" {
		return "", InvalidSpecf("cannot derive repo_connection_id from %q", normalizedRepoURL)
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
	if err := ValidateResourceID(slug, "repo_connection"); err != nil {
		return "", InvalidSpecf("cannot derive valid repo_connection_id from %q; specify repo_connection_id explicitly", normalizedRepoURL)
	}
	return slug, nil
}
