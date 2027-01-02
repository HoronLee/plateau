package biz

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"google.golang.org/protobuf/proto"
)

var resourceIDPattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`)

// ValidateResourceID enforces RFC 1123 lowercase DNS label IDs suitable for Kubernetes object names.
func ValidateResourceID(id, kind string) error {
	if !resourceIDPattern.MatchString(id) {
		return InvalidSpecf("%s id %q must match %s", kind, id, resourceIDPattern.String())
	}
	return nil
}

// NormalizeConfig clones cfg (or creates a default config), applies Servora defaults, and validates URLs.
func NormalizeConfig(in *conf.Devops) (*conf.Devops, error) {
	var cfg *conf.Devops
	if in == nil {
		cfg = &conf.Devops{}
	} else {
		cfg = proto.CloneOf(in)
	}
	if cfg.ZotToken == nil {
		cfg.ZotToken = &conf.ZotToken{}
	}
	if err := cfg.Apply(); err != nil {
		return nil, fmt.Errorf("apply devops config: %w", err)
	}
	cfg.ForgejoPublicUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetForgejoPublicUrl()), "/"))
	cfg.ForgejoInternalUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetForgejoInternalUrl()), "/"))
	cfg.RegistryPublicUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetRegistryPublicUrl()), "/"))
	cfg.RegistryUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetRegistryUrl()), "/"))
	cfg.PacWebhookUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetPacWebhookUrl()), "/"))
	cfg.PacPublicWebhookUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetPacPublicWebhookUrl()), "/"))
	cfg.ArgocdPublicUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetArgocdPublicUrl()), "/"))
	cfg.ArgocdInternalUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetArgocdInternalUrl()), "/"))
	cfg.IdentityInternalUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetIdentityInternalUrl()), "/"))
	cfg.TektonResultsUrl = proto.String(strings.TrimRight(strings.TrimSpace(cfg.GetTektonResultsUrl()), "/"))
	cfg.TektonResultsTlsSecretNamespace = proto.String(strings.TrimSpace(cfg.GetTektonResultsTlsSecretNamespace()))
	cfg.TektonResultsTlsSecretName = proto.String(strings.TrimSpace(cfg.GetTektonResultsTlsSecretName()))
	cfg.TektonResultsCaPath = proto.String(strings.TrimSpace(cfg.GetTektonResultsCaPath()))
	return cfg, nil
}

// RegistryHost extracts host[:port] from RegistryPublicUrl.
func RegistryHost(cfg *conf.Devops) string {
	return extractHost(cfg.GetRegistryPublicUrl())
}

// ForgejoHost extracts host[:port] from ForgejoPublicUrl.
func ForgejoHost(cfg *conf.Devops) string {
	return extractHost(cfg.GetForgejoPublicUrl())
}

func extractHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if parsed, err := url.Parse(trimmed); err == nil {
			return parsed.Host
		}
	}
	return strings.Trim(trimmed, "/")
}
