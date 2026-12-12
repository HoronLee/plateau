package oidc

import (
	"context"
	"fmt"
	"github.com/Servora-Kit/servora/security/loopback"
	"net/url"
	"slices"
	"strings"

	"github.com/zitadel/oidc/v3/pkg/oidc"
)

type (
	rawResourcesKey       struct{}
	requestedResourcesKey struct{}
)

func withRawResources(ctx context.Context, raw []string) context.Context {
	if len(raw) == 0 {
		return ctx
	}
	return context.WithValue(ctx, rawResourcesKey{}, slices.Clone(raw))
}

func rawResourcesFromContext(ctx context.Context) []string {
	raw, _ := ctx.Value(rawResourcesKey{}).([]string)
	return raw
}

func withRequestedResources(ctx context.Context, resources []string) context.Context {
	if len(resources) == 0 {
		return ctx
	}
	return context.WithValue(ctx, requestedResourcesKey{}, slices.Clone(resources))
}

func requestedResourcesFromContext(ctx context.Context) []string {
	resources, _ := ctx.Value(requestedResourcesKey{}).([]string)
	return resources
}

// NormalizeResourceURI validates and canonicalizes an RFC 8707 resource indicator URI.
func NormalizeResourceURI(raw string, allowLoopbackHTTP bool) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.Contains(raw, "#") {
		return "", fmt.Errorf("resource URI %q must be a canonical absolute URI without fragments", raw)
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return "", fmt.Errorf("resource URI %q is malformed", raw)
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !allowLoopbackHTTP || !loopback.IsLoopbackHost(parsed.Hostname()) {
			return "", fmt.Errorf("resource URI %q requires HTTPS except on loopback hosts", raw)
		}
	default:
		return "", fmt.Errorf("resource URI %q uses unsupported scheme %q", raw, parsed.Scheme)
	}
	parsed.Scheme = scheme
	parsed.Host = strings.ToLower(parsed.Host)
	return parsed.String(), nil
}

// NormalizeAllowedResources validates and deduplicates configured RFC 8707 allowed_resources.
func NormalizeAllowedResources(rawList []string, allowLoopbackHTTP bool) ([]string, error) {
	if len(rawList) == 0 {
		return nil, nil
	}
	normalized := make([]string, 0, len(rawList))
	for _, raw := range rawList {
		uri, err := NormalizeResourceURI(strings.TrimSpace(raw), allowLoopbackHTTP)
		if err != nil {
			return nil, fmt.Errorf("OIDC allowed_resources: %w", err)
		}
		if !slices.Contains(normalized, uri) {
			normalized = append(normalized, uri)
		}
	}
	return normalized, nil
}

func parseRequestedResources(rawValues, allowed []string, allowLoopbackHTTP bool) ([]string, error) {
	if len(rawValues) == 0 {
		return nil, nil
	}
	resolved := make([]string, 0, len(rawValues))
	for _, raw := range rawValues {
		uri, err := NormalizeResourceURI(raw, allowLoopbackHTTP)
		if err != nil || !slices.Contains(allowed, uri) {
			return nil, oidc.ErrInvalidTarget()
		}
		if !slices.Contains(resolved, uri) {
			resolved = append(resolved, uri)
		}
	}
	return resolved, nil
}

func narrowResources(authorized, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return slices.Clone(authorized), nil
	}
	for _, item := range requested {
		if !slices.Contains(authorized, item) {
			return nil, oidc.ErrInvalidTarget()
		}
	}
	return slices.Clone(requested), nil
}
