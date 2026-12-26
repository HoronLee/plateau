package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/security/safehttp"
	"github.com/Servora-Kit/servora/security/loopback"
)

const (
	ociRegistryTimeout      = 8 * time.Second
	maxOCIRegistryBodyBytes = 8 << 20 // 8 MiB
	maxOCIConcurrency       = 4
	maxOCIFallbackTags      = 100
	ociAcceptManifestHeader = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
)

const zotGraphQLRepoListQuery = `query RepoListWithNewestImage {
  RepoListWithNewestImage {
    Results {
      Name
      LastUpdated
      Size
      Platforms { Os Arch }
      NewestImage {
        Tag
        Digest
        Size
        PushTimestamp
        LastUpdated
        Manifests {
          Digest
          Size
          LastUpdated
          Platform { Os Arch }
        }
      }
    }
  }
}`

const zotGraphQLImageListQuery = `query ImageList($repo: String!) {
  ImageList(repo: $repo) {
    Results {
      RepoName
      Tag
      Digest
      Size
      PushTimestamp
      LastUpdated
      Manifests {
        Digest
        Size
        LastUpdated
        Platform { Os Arch }
      }
    }
  }
}`

type ociRegistryClient struct {
	publicURL   string
	publicHost  string
	internalURL string
	signer      *biz.OCITokenSigner
	httpClient  *http.Client
	log         *slog.Logger
}

// NewOCIRegistry constructs the read-only OCI registry client talking to in-cluster Zot with OCI v2 fallback.
func NewOCIRegistry(
	cfg *conf.Devops,
	signer *biz.OCITokenSigner,
	logger *slog.Logger,
) (biz.OCIRegistry, error) {
	if signer == nil {
		return nil, fmt.Errorf("devops oci registry: signer is nil")
	}
	normCfg, err := biz.NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ociRegistryClient{
		publicURL:   strings.TrimRight(normCfg.GetRegistryPublicUrl(), "/"),
		publicHost:  biz.RegistryHost(normCfg),
		internalURL: strings.TrimRight(normCfg.GetRegistryUrl(), "/"),
		signer:      signer,
		httpClient:  loopback.NewHTTPClient(ociRegistryTimeout),
		log:         logger.With("scope", "devops/data/oci_registry"),
	}, nil
}

func (c *ociRegistryClient) IsBuiltInRepo(repo string) (string, bool) {
	return biz.ExtractBuiltInRepoPath(repo, c.publicHost)
}

func (c *ociRegistryClient) BuiltInRepoWebURL(repoPath string) string {
	trimmed := strings.Trim(strings.TrimSpace(repoPath), "/")
	if c.publicURL == "" {
		return ""
	}
	if trimmed == "" {
		return c.publicURL
	}
	return c.publicURL + "/image/" + url.PathEscape(trimmed)
}

func (c *ociRegistryClient) ListProjectRepos(ctx context.Context, projectID string) ([]biz.RegistryRepoSummary, bool) {
	if c.internalURL == "" || strings.TrimSpace(projectID) == "" {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, ociRegistryTimeout)
	defer cancel()

	repos, err := c.listProjectReposGraphQL(ctx, projectID)
	if err == nil {
		return repos, false
	}
	c.log.Warn("zot graphql repo list failed, falling back to OCI v2 catalog", "project", projectID, "err", err)

	fallback, fbErr := c.listProjectReposV2(ctx, projectID)
	if fbErr != nil {
		c.log.Warn("oci v2 catalog fallback failed", "project", projectID, "err", fbErr)
		return nil, true
	}
	return fallback, false
}

func (c *ociRegistryClient) ListRepoImages(ctx context.Context, projectID, repoPath string) ([]biz.RegistryImage, bool) {
	if c.internalURL == "" {
		return nil, false
	}
	if _, ok := biz.MatchProjectRepoPath(projectID, repoPath); !ok {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, ociRegistryTimeout)
	defer cancel()

	images, err := c.listRepoImagesGraphQL(ctx, repoPath)
	if err == nil {
		return images, false
	}
	c.log.Warn("zot graphql image list failed, falling back to OCI v2 tags", "repo", repoPath, "err", err)

	fallback, fbErr := c.listRepoImagesV2(ctx, repoPath)
	if fbErr != nil {
		c.log.Warn("oci v2 tags fallback failed", "repo", repoPath, "err", fbErr)
		return nil, true
	}
	return fallback, false
}

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		*f = 0
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*f = flexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	*f = flexInt64(v)
	return nil
}

type zotPlatform struct {
	OS      string `json:"Os"`
	Arch    string `json:"Arch"`
	Variant string `json:"Variant"`
}

type zotManifestSummary struct {
	Digest      string      `json:"Digest"`
	Size        flexInt64   `json:"Size"`
	LastUpdated string      `json:"LastUpdated"`
	Platform    zotPlatform `json:"Platform"`
}

type zotImageSummary struct {
	RepoName      string               `json:"RepoName"`
	Tag           string               `json:"Tag"`
	Digest        string               `json:"Digest"`
	Size          flexInt64            `json:"Size"`
	PushTimestamp string               `json:"PushTimestamp"`
	LastUpdated   string               `json:"LastUpdated"`
	Manifests     []zotManifestSummary `json:"Manifests"`
}

type zotRepoSummary struct {
	Name        string           `json:"Name"`
	LastUpdated string           `json:"LastUpdated"`
	Size        flexInt64        `json:"Size"`
	Platforms   []zotPlatform    `json:"Platforms"`
	NewestImage *zotImageSummary `json:"NewestImage"`
}

type zotGraphQLError struct {
	Message string `json:"message"`
}

type zotRepoListGQLResp struct {
	Data struct {
		RepoListWithNewestImage struct {
			Results []zotRepoSummary `json:"Results"`
		} `json:"RepoListWithNewestImage"`
	} `json:"data"`
	Errors []zotGraphQLError `json:"errors"`
}

type zotImageListGQLResp struct {
	Data struct {
		ImageList struct {
			Results []zotImageSummary `json:"Results"`
		} `json:"ImageList"`
	} `json:"data"`
	Errors []zotGraphQLError `json:"errors"`
}

func (c *ociRegistryClient) listProjectReposGraphQL(ctx context.Context, projectID string) ([]biz.RegistryRepoSummary, error) {
	token, err := c.signer.IssueInternalReadToken([]biz.OCIAccessEntry{
		{Type: "repository", Name: "", Actions: []string{"pull"}},
		{Type: "registry", Name: "catalog", Actions: []string{"*"}},
	})
	if err != nil {
		return nil, err
	}

	var resp zotRepoListGQLResp
	if err := c.doGraphQL(ctx, token, zotGraphQLRepoListQuery, nil, &resp); err != nil {
		return nil, err
	}
	if len(resp.Errors) > 0 {
		return nil, fmt.Errorf("zot graphql error: %s", resp.Errors[0].Message)
	}

	var matched []zotRepoSummary
	for _, r := range resp.Data.RepoListWithNewestImage.Results {
		if _, ok := biz.MatchProjectRepoPath(projectID, r.Name); ok {
			matched = append(matched, r)
		}
	}

	out := make([]biz.RegistryRepoSummary, len(matched))
	sem := make(chan struct{}, maxOCIConcurrency)
	var wg sync.WaitGroup
	for i, r := range matched {
		shortPath, _ := biz.MatchProjectRepoPath(projectID, r.Name)
		repoPath := strings.Trim(r.Name, "/")
		fullRepo := c.publicHost + "/" + repoPath

		var fallbackLatest *biz.RegistryImage
		if r.NewestImage != nil {
			if img, ok := convertZotImageSummary(*r.NewestImage); ok {
				fallbackLatest = &img
			}
		}
		out[i] = biz.RegistryRepoSummary{
			RepoPath:    repoPath,
			FullRepo:    fullRepo,
			ShortPath:   shortPath,
			LatestImage: fallbackLatest,
		}
		if fallbackLatest != nil {
			out[i].ArtifactCount = 1
		}

		wg.Add(1)
		go func(idx int, rp string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			imgs, imgErr := c.listRepoImagesGraphQL(ctx, rp)
			if imgErr != nil || len(imgs) == 0 {
				return
			}
			out[idx].ArtifactCount = int32(len(imgs))
			latest := newestRegistryImage(imgs)
			out[idx].LatestImage = &latest
		}(i, repoPath)
	}
	wg.Wait()
	return out, nil
}

func (c *ociRegistryClient) listRepoImagesGraphQL(ctx context.Context, repoPath string) ([]biz.RegistryImage, error) {
	token, err := c.signer.IssueInternalReadToken([]biz.OCIAccessEntry{
		{Type: "repository", Name: repoPath, Actions: []string{"pull"}},
	})
	if err != nil {
		return nil, err
	}

	var resp zotImageListGQLResp
	if err := c.doGraphQL(ctx, token, zotGraphQLImageListQuery, map[string]any{"repo": repoPath}, &resp); err != nil {
		return nil, err
	}
	if len(resp.Errors) > 0 {
		return nil, fmt.Errorf("zot graphql error: %s", resp.Errors[0].Message)
	}
	return groupZotImageSummaries(resp.Data.ImageList.Results), nil
}

func (c *ociRegistryClient) doGraphQL(ctx context.Context, token, query string, variables map[string]any, out any) error {
	payload := map[string]any{"query": query}
	if len(variables) > 0 {
		payload["variables"] = variables
	}
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.internalURL+"/v2/_zot/ext/search", bytes.NewReader(rawReq))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := safehttp.ReadBounded(resp.Body, maxOCIRegistryBodyBytes)
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("zot graphql returned HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

func groupZotImageSummaries(summaries []zotImageSummary) []biz.RegistryImage {
	type acc struct {
		img       biz.RegistryImage
		platforms []string
	}
	byDigest := make(map[string]*acc, len(summaries))
	for _, s := range summaries {
		converted, ok := convertZotImageSummary(s)
		if !ok {
			continue
		}
		entry, exists := byDigest[converted.Digest]
		if !exists {
			entry = &acc{img: converted}
			if converted.Platform != "" {
				entry.platforms = strings.Split(converted.Platform, ", ")
			}
			byDigest[converted.Digest] = entry
			continue
		}
		entry.img.Tags = append(entry.img.Tags, converted.Tags...)
		if converted.SizeBytes > entry.img.SizeBytes {
			entry.img.SizeBytes = converted.SizeBytes
		}
		if converted.PushTime.After(entry.img.PushTime) {
			entry.img.PushTime = converted.PushTime
		}
		if converted.Platform != "" {
			for _, p := range strings.Split(converted.Platform, ", ") {
				if p != "" && !slices.Contains(entry.platforms, p) {
					entry.platforms = append(entry.platforms, p)
				}
			}
		}
	}
	out := make([]biz.RegistryImage, 0, len(byDigest))
	for _, entry := range byDigest {
		entry.img.Tags = biz.SortArtifactTags(entry.img.Tags)
		slices.Sort(entry.platforms)
		entry.img.Platform = strings.Join(entry.platforms, ", ")
		out = append(out, entry.img)
	}
	return out
}

func convertZotImageSummary(s zotImageSummary) (biz.RegistryImage, bool) {
	digest, ok := biz.ValidateOCIDigest(s.Digest)
	if !ok && len(s.Manifests) == 1 {
		digest, ok = biz.ValidateOCIDigest(s.Manifests[0].Digest)
	}
	if !ok {
		return biz.RegistryImage{}, false
	}

	var platforms []string
	size := int64(s.Size)
	pushTime := parseRegistryTime(s.PushTimestamp)
	if pushTime.IsZero() {
		pushTime = parseRegistryTime(s.LastUpdated)
	}
	var manifestSizeSum int64
	for _, m := range s.Manifests {
		if p := formatPlatform(m.Platform.OS, m.Platform.Arch, m.Platform.Variant); p != "" && !slices.Contains(platforms, p) {
			platforms = append(platforms, p)
		}
		if int64(m.Size) > 0 {
			manifestSizeSum += int64(m.Size)
		}
		if pushTime.IsZero() {
			if mt := parseRegistryTime(m.LastUpdated); mt.After(pushTime) {
				pushTime = mt
			}
		}
	}
	if size <= 0 {
		size = manifestSizeSum
	}
	slices.Sort(platforms)

	var tags []string
	if t := strings.TrimSpace(s.Tag); t != "" {
		tags = []string{t}
	}
	return biz.RegistryImage{
		Digest:    digest,
		Tags:      tags,
		Platform:  strings.Join(platforms, ", "),
		SizeBytes: size,
		PushTime:  pushTime,
	}, true
}

func (c *ociRegistryClient) listProjectReposV2(ctx context.Context, projectID string) ([]biz.RegistryRepoSummary, error) {
	token, err := c.signer.IssueInternalReadToken([]biz.OCIAccessEntry{
		{Type: "repository", Name: "", Actions: []string{"pull"}},
		{Type: "registry", Name: "catalog", Actions: []string{"*"}},
	})
	if err != nil {
		return nil, err
	}

	var catalog struct {
		Repositories []string `json:"repositories"`
	}
	if err := c.doV2JSON(ctx, token, "/v2/_catalog?n=1000", "application/json", &catalog); err != nil {
		return nil, err
	}

	var matched []string
	for _, repo := range catalog.Repositories {
		if _, ok := biz.MatchProjectRepoPath(projectID, repo); ok {
			matched = append(matched, strings.Trim(repo, "/"))
		}
	}
	out := make([]biz.RegistryRepoSummary, len(matched))
	sem := make(chan struct{}, maxOCIConcurrency)
	var wg sync.WaitGroup
	for i, rp := range matched {
		shortPath, _ := biz.MatchProjectRepoPath(projectID, rp)
		out[i] = biz.RegistryRepoSummary{
			RepoPath:  rp,
			FullRepo:  c.publicHost + "/" + rp,
			ShortPath: shortPath,
		}
		wg.Add(1)
		go func(idx int, repoPath string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			imgs, imgErr := c.listRepoImagesV2(ctx, repoPath)
			if imgErr != nil || len(imgs) == 0 {
				return
			}
			out[idx].ArtifactCount = int32(len(imgs))
			latest := newestRegistryImage(imgs)
			out[idx].LatestImage = &latest
		}(i, rp)
	}
	wg.Wait()
	return out, nil
}

func (c *ociRegistryClient) listRepoImagesV2(ctx context.Context, repoPath string) ([]biz.RegistryImage, error) {
	token, err := c.signer.IssueInternalReadToken([]biz.OCIAccessEntry{
		{Type: "repository", Name: repoPath, Actions: []string{"pull"}},
	})
	if err != nil {
		return nil, err
	}

	var tagsResp struct {
		Tags []string `json:"tags"`
	}
	if err := c.doV2JSON(ctx, token, "/v2/"+escapeRepoPath(repoPath)+"/tags/list", "application/json", &tagsResp); err != nil {
		if errors.Is(err, biz.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	tags := tagsResp.Tags
	if len(tags) > maxOCIFallbackTags {
		tags = tags[:maxOCIFallbackTags]
	}

	type tagResult struct {
		img biz.RegistryImage
		ok  bool
	}
	results := make([]tagResult, len(tags))
	sem := make(chan struct{}, maxOCIConcurrency)
	var wg sync.WaitGroup
	for i, tag := range tags {
		wg.Add(1)
		go func(idx int, tagName string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			img, ok := c.fetchManifestV2(ctx, token, repoPath, tagName)
			results[idx] = tagResult{img: img, ok: ok}
		}(i, tag)
	}
	wg.Wait()

	byDigest := make(map[string]*biz.RegistryImage)
	for _, res := range results {
		if !res.ok {
			continue
		}
		existing, exists := byDigest[res.img.Digest]
		if !exists {
			cp := res.img
			byDigest[res.img.Digest] = &cp
			continue
		}
		existing.Tags = append(existing.Tags, res.img.Tags...)
		if res.img.SizeBytes > existing.SizeBytes {
			existing.SizeBytes = res.img.SizeBytes
		}
		if existing.Platform == "" {
			existing.Platform = res.img.Platform
		}
	}
	out := make([]biz.RegistryImage, 0, len(byDigest))
	for _, img := range byDigest {
		img.Tags = biz.SortArtifactTags(img.Tags)
		out = append(out, *img)
	}
	return out, nil
}

func (c *ociRegistryClient) fetchManifestV2(ctx context.Context, token, repoPath, tag string) (biz.RegistryImage, bool) {
	endpoint := c.internalURL + "/v2/" + escapeRepoPath(repoPath) + "/manifests/" + url.PathEscape(tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return biz.RegistryImage{}, false
	}
	req.Header.Set("Accept", ociAcceptManifestHeader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return biz.RegistryImage{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return biz.RegistryImage{}, false
	}
	body, err := safehttp.ReadBounded(resp.Body, maxOCIRegistryBodyBytes)
	if err != nil {
		return biz.RegistryImage{}, false
	}

	digest, ok := biz.ValidateOCIDigest(resp.Header.Get("Docker-Content-Digest"))
	if !ok {
		sum := sha256.Sum256(body)
		digest = "sha256:" + hex.EncodeToString(sum[:])
	}

	var doc struct {
		Config struct {
			Size int64 `json:"size"`
		} `json:"config"`
		Layers []struct {
			Size int64 `json:"size"`
		} `json:"layers"`
		Manifests []struct {
			Size     int64 `json:"size"`
			Platform struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
				Variant      string `json:"variant"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	_ = json.Unmarshal(body, &doc)

	var totalSize int64
	var platforms []string
	if len(doc.Manifests) > 0 {
		for _, m := range doc.Manifests {
			totalSize += m.Size
			if p := formatPlatform(m.Platform.OS, m.Platform.Architecture, m.Platform.Variant); p != "" && !slices.Contains(platforms, p) {
				platforms = append(platforms, p)
			}
		}
	} else {
		totalSize = doc.Config.Size
		for _, l := range doc.Layers {
			totalSize += l.Size
		}
	}
	slices.Sort(platforms)
	return biz.RegistryImage{
		Digest:    digest,
		Tags:      []string{tag},
		Platform:  strings.Join(platforms, ", "),
		SizeBytes: totalSize,
	}, true
}

func (c *ociRegistryClient) doV2JSON(ctx context.Context, token, path, accept string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.internalURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", accept)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return biz.ErrNotFound
	}
	body, err := safehttp.ReadBounded(resp.Body, maxOCIRegistryBodyBytes)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("oci v2 %s returned HTTP %d", path, resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

func escapeRepoPath(repoPath string) string {
	parts := strings.Split(strings.Trim(repoPath, "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func formatPlatform(osName, arch, variant string) string {
	osName = strings.TrimSpace(osName)
	arch = strings.TrimSpace(arch)
	variant = strings.TrimSpace(variant)
	if osName == "" || arch == "" || strings.EqualFold(osName, "unknown") || strings.EqualFold(arch, "unknown") {
		return ""
	}
	if variant != "" {
		return osName + "/" + arch + "/" + variant
	}
	return osName + "/" + arch
}

func parseRegistryTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func newestRegistryImage(images []biz.RegistryImage) biz.RegistryImage {
	best := images[0]
	for _, img := range images[1:] {
		if img.PushTime.After(best.PushTime) || (img.PushTime.Equal(best.PushTime) && img.Digest < best.Digest) {
			best = img
		}
	}
	return best
}
