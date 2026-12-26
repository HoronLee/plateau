package biz

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
)

var (
	ociDigestPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	commitSHATagRegexp = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// RegistryImage summarizes one immutable OCI image digest stored in a registry repository.
type RegistryImage struct {
	Digest    string
	Tags      []string
	Platform  string
	SizeBytes int64
	PushTime  time.Time
}

// RegistryRepoSummary summarizes one OCI repository under a project in the built-in registry.
type RegistryRepoSummary struct {
	RepoPath      string
	FullRepo      string
	ShortPath     string
	ArtifactCount int32
	LatestImage   *RegistryImage
}

// OCIRegistry abstracts read-only queries against the built-in OCI registry (and future external registry adapters).
type OCIRegistry interface {
	IsBuiltInRepo(repo string) (repoPath string, ok bool)
	BuiltInRepoWebURL(repoPath string) string
	ListProjectRepos(ctx context.Context, projectID string) (repos []RegistryRepoSummary, degraded bool)
	ListRepoImages(ctx context.Context, projectID, repoPath string) (images []RegistryImage, degraded bool)
}

// ValidateOCIDigest normalizes and validates an immutable sha256 OCI digest.
func ValidateOCIDigest(raw string) (string, bool) {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if !ociDigestPattern.MatchString(cleaned) {
		return "", false
	}
	return cleaned, true
}

// ParseImageReference splits an OCI image reference into normalized repo, optional tag, and optional sha256 digest.
func ParseImageReference(raw string) (repo, tag, digest string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", ""
	}
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimRight(s, "/")

	if idx := strings.IndexByte(s, '@'); idx >= 0 {
		if valid, ok := ValidateOCIDigest(s[idx+1:]); ok {
			digest = valid
		}
		s = s[:idx]
	}

	lastSlash := strings.LastIndexByte(s, '/')
	if colon := strings.LastIndexByte(s, ':'); colon > lastSlash {
		tag = strings.TrimSpace(s[colon+1:])
		s = s[:colon]
	}
	repo = strings.TrimRight(strings.TrimSpace(s), "/")
	return repo, tag, digest
}

// NormalizeOCIRepo strips scheme, trailing slashes, tags, and digests from an OCI repository reference.
func NormalizeOCIRepo(raw string) string {
	repo, _, _ := ParseImageReference(raw)
	return repo
}

// IsBuildCacheRepoPath reports whether an OCI repository reference or path points to BuildKit registry cache.
func IsBuildCacheRepoPath(repoOrPath string) bool {
	cleaned := strings.ToLower(strings.Trim(NormalizeOCIRepo(repoOrPath), "/"))
	if cleaned == "" {
		return false
	}
	segments := strings.Split(cleaned, "/")
	for i, seg := range segments {
		if seg == "buildcache" && i >= 1 {
			return true
		}
	}
	return false
}

// ExtractBuiltInRepoPath extracts the repository path relative to builtInHost if repo targets that host.
func ExtractBuiltInRepoPath(repo, builtInHost string) (string, bool) {
	host := strings.ToLower(strings.TrimSpace(builtInHost))
	if host == "" {
		return "", false
	}
	normalized := NormalizeOCIRepo(repo)
	if normalized == "" {
		return "", false
	}
	slash := strings.IndexByte(normalized, '/')
	if slash <= 0 {
		return "", false
	}
	if !strings.EqualFold(normalized[:slash], host) {
		return "", false
	}
	repoPath := strings.Trim(normalized[slash+1:], "/")
	if repoPath == "" {
		return "", false
	}
	return repoPath, true
}

// MatchProjectRepoPath validates that repoPath belongs strictly to projectID and is not a buildcache path.
func MatchProjectRepoPath(projectID, repoPath string) (string, bool) {
	projectID = strings.TrimSpace(projectID)
	repoPath = strings.Trim(strings.TrimSpace(repoPath), "/")
	if projectID == "" || repoPath == "" {
		return "", false
	}
	prefix := projectID + "/"
	if !strings.HasPrefix(repoPath, prefix) {
		return "", false
	}
	shortPath := strings.TrimPrefix(repoPath, prefix)
	if shortPath == "" {
		return "", false
	}
	for _, seg := range strings.Split(shortPath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	if IsBuildCacheRepoPath(repoPath) {
		return "", false
	}
	return shortPath, true
}

// DefaultAppArtifactRepo builds the default built-in OCI repository path for a project application.
func DefaultAppArtifactRepo(cfg *conf.Devops, projectID, appID string) string {
	host := RegistryHost(cfg)
	if host == "" || projectID == "" || appID == "" {
		return ""
	}
	return host + "/" + projectID + "/" + appID
}

// SortArtifactTags deduplicates and orders tags with human-readable tags before full 40-char commit SHA tags.
func SortArtifactTags(tags []string) []string {
	var out []string
	for _, raw := range tags {
		t := strings.TrimSpace(raw)
		if t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		aLatest := a == "latest"
		bLatest := b == "latest"
		if aLatest != bLatest {
			if aLatest {
				return -1
			}
			return 1
		}
		aSHA := commitSHATagRegexp.MatchString(strings.ToLower(a))
		bSHA := commitSHATagRegexp.MatchString(strings.ToLower(b))
		if aSHA != bSHA {
			if !aSHA {
				return -1
			}
			return 1
		}
		return strings.Compare(b, a)
	})
	return out
}
