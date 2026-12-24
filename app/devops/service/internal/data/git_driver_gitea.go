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

// giteaDriver supports both Forgejo and Gitea via the Gitea v1 REST API.
type giteaDriver struct{}

type giteaRepoResponse struct {
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	CloneURL      string `json:"clone_url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Owner         struct {
		Login    string `json:"login"`
		Username string `json:"username"`
		FullName string `json:"full_name"`
	} `json:"owner"`
}

type giteaHook struct {
	ID     int64             `json:"id"`
	Type   string            `json:"type"`
	Active bool              `json:"active"`
	Events []string          `json:"events"`
	Config map[string]string `json:"config"`
}

type giteaContentEntry struct {
	Name          string `json:"name"`
	Path          string `json:"path"`
	Type          string `json:"type"`
	SHA           string `json:"sha"`
	LastCommitSHA string `json:"last_commit_sha"`
	HTMLURL       string `json:"html_url"`
	Encoding      string `json:"encoding"`
	Content       string `json:"content"`
}

func giteaHeaders(token string) map[string]string {
	if strings.TrimSpace(token) == "" {
		return nil
	}
	return map[string]string{
		"Authorization": "token " + strings.TrimSpace(token),
	}
}

func (giteaDriver) listAccessibleRepos(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint) ([]*devopsv1.DiscoveredRepo, error) {
	endpoint := strings.TrimRight(target.baseURL, "/") + "/api/v1/user/repos?limit=50"
	var raw []giteaRepoResponse
	if err := doGitJSON(ctx, target.client, http.MethodGet, endpoint, giteaHeaders(ep.Token), nil, &raw); err != nil {
		return nil, err
	}
	out := make([]*devopsv1.DiscoveredRepo, 0, len(raw))
	for _, item := range raw {
		repoURL := item.HTMLURL
		if repoURL == "" {
			repoURL = item.CloneURL
		}
		repoURL = stripGitSuffixURL(target.normalizePublicURL(repoURL))
		owner := item.Owner.Login
		if owner == "" {
			owner = item.Owner.Username
		}
		out = append(out, &devopsv1.DiscoveredRepo{
			FullName:      item.FullName,
			DisplayName:   item.Name,
			RepoUrl:       repoURL,
			DefaultBranch: item.DefaultBranch,
			Private:       item.Private,
			OwnerName:     owner,
		})
	}
	return out, nil
}

func (giteaDriver) ensureWebhook(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, targetURL, secret string) error {
	owner, repo, _, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return err
	}
	base := strings.TrimRight(target.baseURL, "/")
	hooksURL := fmt.Sprintf("%s/api/v1/repos/%s/%s/hooks?limit=50", base, url.PathEscape(owner), url.PathEscape(repo))
	headers := giteaHeaders(ep.Token)

	var existing []giteaHook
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
		patchURL := fmt.Sprintf("%s/api/v1/repos/%s/%s/hooks/%d", base, url.PathEscape(owner), url.PathEscape(repo), matchedID)
		body := map[string]any{
			"active": true,
			"events": events,
			"config": cfg,
		}
		return doGitJSON(ctx, target.client, http.MethodPatch, patchURL, headers, body, nil)
	}

	createURL := fmt.Sprintf("%s/api/v1/repos/%s/%s/hooks", base, url.PathEscape(owner), url.PathEscape(repo))
	body := map[string]any{
		"type":   "gitea",
		"active": true,
		"events": events,
		"config": cfg,
	}
	return doGitJSON(ctx, target.client, http.MethodPost, createURL, headers, body, nil)
}

func (giteaDriver) readTektonFiles(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, ref string) (*biz.RepoTektonSnapshot, error) {
	owner, repo, _, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return nil, err
	}
	defaultBranch, err := fetchGiteaDefaultBranch(ctx, target, owner, repo, ep.Token)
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

	base := strings.TrimRight(target.baseURL, "/")
	contentsURL := fmt.Sprintf("%s/api/v1/repos/%s/%s/contents", base, url.PathEscape(owner), url.PathEscape(repo))
	query := "?ref=" + url.QueryEscape(resolvedRef)
	headers := giteaHeaders(ep.Token)

	var entries []giteaContentEntry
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

	files := make([]biz.RawTektonFile, 0, len(fileNames))
	for _, name := range fileNames {
		rawFile, fileErr := fetchGiteaTektonFile(ctx, target, owner, repo, name, resolvedRef, ep.Token)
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

func (giteaDriver) readTektonFile(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, fileName, ref string) (*biz.RepoTektonSnapshot, *biz.RawTektonFile, error) {
	owner, repo, _, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return nil, nil, err
	}
	defaultBranch, err := fetchGiteaDefaultBranch(ctx, target, owner, repo, ep.Token)
	if err != nil {
		return nil, nil, err
	}
	resolvedRef := strings.TrimSpace(ref)
	if resolvedRef == "" {
		resolvedRef = defaultBranch
	}
	rawFile, err := fetchGiteaTektonFile(ctx, target, owner, repo, fileName, resolvedRef, ep.Token)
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

func fetchGiteaDefaultBranch(ctx context.Context, target gitCallTarget, owner, repo, token string) (string, error) {
	endpoint := fmt.Sprintf("%s/api/v1/repos/%s/%s", strings.TrimRight(target.baseURL, "/"), url.PathEscape(owner), url.PathEscape(repo))
	var meta giteaRepoResponse
	if err := doGitJSON(ctx, target.client, http.MethodGet, endpoint, giteaHeaders(token), nil, &meta); err != nil {
		return "", err
	}
	if strings.TrimSpace(meta.DefaultBranch) == "" {
		return "main", nil
	}
	return strings.TrimSpace(meta.DefaultBranch), nil
}

func fetchGiteaTektonFile(ctx context.Context, target gitCallTarget, owner, repo, fileName, ref, token string) (*biz.RawTektonFile, error) {
	filePath := tektonDirName + "/" + fileName
	endpoint := fmt.Sprintf("%s/api/v1/repos/%s/%s/contents/%s/%s", strings.TrimRight(target.baseURL, "/"), url.PathEscape(owner), url.PathEscape(repo), tektonDirName, url.PathEscape(fileName))
	if ref != "" {
		endpoint += "?ref=" + url.QueryEscape(ref)
	}
	var entry giteaContentEntry
	if err := doGitJSON(ctx, target.client, http.MethodGet, endpoint, giteaHeaders(token), nil, &entry); err != nil {
		return nil, err
	}
	rawYAML, err := decodeBase64Content(entry.Content)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrGitUpstreamUnavailable, err)
	}
	commitSHA := strings.TrimSpace(entry.LastCommitSHA)
	if commitSHA == "" {
		commitSHA = strings.TrimSpace(entry.SHA)
	}
	webURL := target.normalizePublicURL(entry.HTMLURL)
	if webURL == "" && target.publicBase != "" {
		webURL = fmt.Sprintf("%s/%s/%s/src/branch/%s/%s", strings.TrimRight(target.publicBase, "/"), owner, repo, url.PathEscape(ref), filePath)
	}
	return &biz.RawTektonFile{
		FileName:  fileName,
		FilePath:  filePath,
		CommitSHA: commitSHA,
		WebURL:    webURL,
		RawYAML:   rawYAML,
	}, nil
}
