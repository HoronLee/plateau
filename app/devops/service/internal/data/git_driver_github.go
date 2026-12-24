package data

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
)

type githubDriver struct{}

type githubRepoResponse struct {
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

type githubHook struct {
	ID     int64             `json:"id"`
	Active bool              `json:"active"`
	Events []string          `json:"events"`
	Config map[string]string `json:"config"`
}

type githubContentEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Type     string `json:"type"`
	SHA      string `json:"sha"`
	HTMLURL  string `json:"html_url"`
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

type githubCommitSummary struct {
	SHA string `json:"sha"`
}

func githubAPIBase(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	parsed, err := url.Parse(trimmed)
	if err == nil && strings.EqualFold(parsed.Host, "github.com") {
		return "https://api.github.com"
	}
	if strings.HasSuffix(trimmed, "/api/v3") {
		return trimmed
	}
	return trimmed + "/api/v3"
}

func githubHeaders(token string) map[string]string {
	h := map[string]string{
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
	}
	if strings.TrimSpace(token) != "" {
		h["Authorization"] = "Bearer " + strings.TrimSpace(token)
	}
	return h
}

func (githubDriver) listAccessibleRepos(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint) ([]*devopsv1.DiscoveredRepo, error) {
	endpoint := githubAPIBase(target.baseURL) + "/user/repos?sort=updated&per_page=50"
	var raw []githubRepoResponse
	if err := doGitJSON(ctx, target.client, http.MethodGet, endpoint, githubHeaders(ep.Token), nil, &raw); err != nil {
		return nil, err
	}
	out := make([]*devopsv1.DiscoveredRepo, 0, len(raw))
	for _, item := range raw {
		out = append(out, &devopsv1.DiscoveredRepo{
			FullName:      item.FullName,
			DisplayName:   item.Name,
			RepoUrl:       stripGitSuffixURL(item.HTMLURL),
			DefaultBranch: item.DefaultBranch,
			Private:       item.Private,
			OwnerName:     item.Owner.Login,
		})
	}
	return out, nil
}

func (githubDriver) ensureWebhook(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, targetURL, secret string) error {
	owner, repo, _, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return err
	}
	apiBase := githubAPIBase(target.baseURL)
	hooksURL := fmt.Sprintf("%s/repos/%s/%s/hooks?per_page=50", apiBase, url.PathEscape(owner), url.PathEscape(repo))
	headers := githubHeaders(ep.Token)

	var existing []githubHook
	if err := doGitJSON(ctx, target.client, http.MethodGet, hooksURL, headers, nil, &existing); err != nil {
		return err
	}

	events := []string{"push", "pull_request", "issue_comment", "create"}
	cfg := map[string]string{
		"url":          targetURL,
		"content_type": "json",
		"secret":       secret,
	}

	var matchedID int64
	for _, h := range existing {
		if strings.TrimRight(strings.TrimSpace(h.Config["url"]), "/") == strings.TrimRight(targetURL, "/") {
			matchedID = h.ID
			break
		}
	}

	if matchedID > 0 {
		patchURL := fmt.Sprintf("%s/repos/%s/%s/hooks/%d", apiBase, url.PathEscape(owner), url.PathEscape(repo), matchedID)
		body := map[string]any{
			"active": true,
			"events": events,
			"config": cfg,
		}
		return doGitJSON(ctx, target.client, http.MethodPatch, patchURL, headers, body, nil)
	}

	createURL := fmt.Sprintf("%s/repos/%s/%s/hooks", apiBase, url.PathEscape(owner), url.PathEscape(repo))
	body := map[string]any{
		"name":   "web",
		"active": true,
		"events": events,
		"config": cfg,
	}
	return doGitJSON(ctx, target.client, http.MethodPost, createURL, headers, body, nil)
}

func (githubDriver) readTektonFiles(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, ref string) (*biz.RepoTektonSnapshot, error) {
	owner, repo, _, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return nil, err
	}
	apiBase := githubAPIBase(target.baseURL)
	defaultBranch, err := fetchGitHubDefaultBranch(ctx, target.client, apiBase, owner, repo, ep.Token)
	if err != nil {
		return nil, err
	}
	resolvedRef := strings.TrimSpace(ref)
	if resolvedRef == "" {
		resolvedRef = defaultBranch
	}
	snapshot := &biz.RepoTektonSnapshot{
		DefaultBranch: defaultBranch,
		ResolvedRef:   resolvedRef,
	}

	contentsURL := fmt.Sprintf("%s/repos/%s/%s/contents", apiBase, url.PathEscape(owner), url.PathEscape(repo))
	query := "?ref=" + url.QueryEscape(resolvedRef)
	headers := githubHeaders(ep.Token)
	var entries []githubContentEntry
	if err := doGitJSON(ctx, target.client, http.MethodGet, contentsURL+"/"+tektonDirName+query, headers, nil, &entries); err != nil {
		if errors.Is(err, biz.ErrNotFound) {
			return missingTektonDirectory(ctx, target.client, contentsURL+query, headers, snapshot)
		}
		return nil, err
	}

	var fileNames []string
	for _, entry := range entries {
		if entry.Type != "" && entry.Type != "file" {
			continue
		}
		if isTektonYAMLFile(entry.Name) {
			fileNames = append(fileNames, entry.Name)
		}
	}
	slices.Sort(fileNames)
	if len(fileNames) == 0 {
		snapshot.DirState = devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_MISSING
		snapshot.DirMessage = ".tekton/ 目录中暂无 YAML 流水线定义"
		return snapshot, nil
	}
	if len(fileNames) > maxTektonFiles {
		fileNames = fileNames[:maxTektonFiles]
	}

	branchCommitSHA := fetchGitHubLatestCommitSHA(ctx, target.client, apiBase, owner, repo, resolvedRef, ep.Token)
	files := make([]biz.RawTektonFile, 0, len(fileNames))
	for _, name := range fileNames {
		rawFile, fileErr := fetchGitHubTektonFile(ctx, target.client, apiBase, owner, repo, name, resolvedRef, branchCommitSHA, ep.Token)
		if fileErr != nil {
			if errors.Is(fileErr, biz.ErrNotFound) {
				continue
			}
			return nil, fileErr
		}
		files = append(files, *rawFile)
	}
	snapshot.DirState = devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_PRESENT
	snapshot.Files = files
	return snapshot, nil
}

func (githubDriver) readTektonFile(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, fileName, ref string) (*biz.RepoTektonSnapshot, *biz.RawTektonFile, error) {
	owner, repo, _, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return nil, nil, err
	}
	apiBase := githubAPIBase(target.baseURL)
	defaultBranch, err := fetchGitHubDefaultBranch(ctx, target.client, apiBase, owner, repo, ep.Token)
	if err != nil {
		return nil, nil, err
	}
	resolvedRef := strings.TrimSpace(ref)
	if resolvedRef == "" {
		resolvedRef = defaultBranch
	}
	branchCommitSHA := fetchGitHubLatestCommitSHA(ctx, target.client, apiBase, owner, repo, resolvedRef, ep.Token)
	rawFile, err := fetchGitHubTektonFile(ctx, target.client, apiBase, owner, repo, fileName, resolvedRef, branchCommitSHA, ep.Token)
	if err != nil {
		return nil, nil, err
	}
	snapshot := &biz.RepoTektonSnapshot{
		DefaultBranch: defaultBranch,
		ResolvedRef:   resolvedRef,
		DirState:      devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_PRESENT,
	}
	return snapshot, rawFile, nil
}

func fetchGitHubDefaultBranch(ctx context.Context, client *http.Client, apiBase, owner, repo, token string) (string, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/%s", apiBase, url.PathEscape(owner), url.PathEscape(repo))
	var meta githubRepoResponse
	if err := doGitJSON(ctx, client, http.MethodGet, endpoint, githubHeaders(token), nil, &meta); err != nil {
		return "", err
	}
	if strings.TrimSpace(meta.DefaultBranch) == "" {
		return "main", nil
	}
	return strings.TrimSpace(meta.DefaultBranch), nil
}

func fetchGitHubLatestCommitSHA(ctx context.Context, client *http.Client, apiBase, owner, repo, ref, token string) string {
	endpoint := fmt.Sprintf("%s/repos/%s/%s/commits?sha=%s&per_page=1", apiBase, url.PathEscape(owner), url.PathEscape(repo), url.QueryEscape(ref))
	var commits []githubCommitSummary
	if err := doGitJSON(ctx, client, http.MethodGet, endpoint, githubHeaders(token), nil, &commits); err != nil || len(commits) == 0 {
		return ""
	}
	return strings.TrimSpace(commits[0].SHA)
}

func fetchGitHubTektonFile(ctx context.Context, client *http.Client, apiBase, owner, repo, fileName, ref, fallbackCommitSHA, token string) (*biz.RawTektonFile, error) {
	filePath := tektonDirName + "/" + fileName
	endpoint := fmt.Sprintf("%s/repos/%s/%s/contents/%s/%s", apiBase, url.PathEscape(owner), url.PathEscape(repo), tektonDirName, url.PathEscape(fileName))
	if ref != "" {
		endpoint += "?ref=" + url.QueryEscape(ref)
	}
	var entry githubContentEntry
	if err := doGitJSON(ctx, client, http.MethodGet, endpoint, githubHeaders(token), nil, &entry); err != nil {
		return nil, err
	}
	rawYAML, err := decodeBase64Content(entry.Content)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrGitUpstreamUnavailable, err)
	}
	commitSHA := fallbackCommitSHA
	if commitSHA == "" {
		commitSHA = strings.TrimSpace(entry.SHA)
	}
	return &biz.RawTektonFile{
		FileName:  fileName,
		FilePath:  filePath,
		CommitSHA: commitSHA,
		WebURL:    strings.TrimSpace(entry.HTMLURL),
		RawYAML:   rawYAML,
	}, nil
}
