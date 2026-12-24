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

type gitlabDriver struct{}

type gitlabProjectResponse struct {
	Name              string `json:"name"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
	DefaultBranch     string `json:"default_branch"`
	Visibility        string `json:"visibility"`
	Namespace         struct {
		FullPath string `json:"full_path"`
		Path     string `json:"path"`
	} `json:"namespace"`
}

type gitlabHook struct {
	ID  int64  `json:"id"`
	URL string `json:"url"`
}

type gitlabTreeEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"`
}

type gitlabFileResponse struct {
	FileName      string `json:"file_name"`
	FilePath      string `json:"file_path"`
	Content       string `json:"content"`
	CommitID      string `json:"commit_id"`
	LastCommitID  string `json:"last_commit_id"`
	ContentSHA256 string `json:"content_sha256"`
}

func gitlabAPIBase(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/api/v4") {
		return trimmed
	}
	return trimmed + "/api/v4"
}

func gitlabHeaders(token string) map[string]string {
	if strings.TrimSpace(token) == "" {
		return nil
	}
	return map[string]string{
		"PRIVATE-TOKEN": strings.TrimSpace(token),
	}
}

func (gitlabDriver) listAccessibleRepos(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint) ([]*devopsv1.DiscoveredRepo, error) {
	endpoint := gitlabAPIBase(target.baseURL) + "/projects?membership=true&order_by=updated_at&per_page=50"
	var raw []gitlabProjectResponse
	if err := doGitJSON(ctx, target.client, http.MethodGet, endpoint, gitlabHeaders(ep.Token), nil, &raw); err != nil {
		return nil, err
	}
	out := make([]*devopsv1.DiscoveredRepo, 0, len(raw))
	for _, item := range raw {
		owner := item.Namespace.FullPath
		if owner == "" {
			owner = item.Namespace.Path
		}
		out = append(out, &devopsv1.DiscoveredRepo{
			FullName:      item.PathWithNamespace,
			DisplayName:   item.Name,
			RepoUrl:       stripGitSuffixURL(item.WebURL),
			DefaultBranch: item.DefaultBranch,
			Private:       item.Visibility != "public",
			OwnerName:     owner,
		})
	}
	return out, nil
}

func (gitlabDriver) ensureWebhook(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, targetURL, secret string) error {
	_, _, fullPath, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return err
	}
	apiBase := gitlabAPIBase(target.baseURL)
	encodedProject := url.PathEscape(fullPath)
	hooksURL := fmt.Sprintf("%s/projects/%s/hooks?per_page=50", apiBase, encodedProject)
	headers := gitlabHeaders(ep.Token)

	var existing []gitlabHook
	if err := doGitJSON(ctx, target.client, http.MethodGet, hooksURL, headers, nil, &existing); err != nil {
		return err
	}

	body := map[string]any{
		"url":                   targetURL,
		"token":                 secret,
		"push_events":           true,
		"merge_requests_events": true,
		"note_events":           true,
		"tag_push_events":       true,
	}

	var matchedID int64
	for _, h := range existing {
		if strings.TrimRight(strings.TrimSpace(h.URL), "/") == strings.TrimRight(targetURL, "/") {
			matchedID = h.ID
			break
		}
	}
	if matchedID > 0 {
		putURL := fmt.Sprintf("%s/projects/%s/hooks/%d", apiBase, encodedProject, matchedID)
		return doGitJSON(ctx, target.client, http.MethodPut, putURL, headers, body, nil)
	}
	createURL := fmt.Sprintf("%s/projects/%s/hooks", apiBase, encodedProject)
	return doGitJSON(ctx, target.client, http.MethodPost, createURL, headers, body, nil)
}

func (gitlabDriver) readTektonFiles(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, ref string) (*biz.RepoTektonSnapshot, error) {
	_, _, fullPath, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return nil, err
	}
	apiBase := gitlabAPIBase(target.baseURL)
	encodedProject := url.PathEscape(fullPath)
	meta, err := fetchGitLabProject(ctx, target.client, apiBase, encodedProject, ep.Token)
	if err != nil {
		return nil, err
	}
	defaultBranch := strings.TrimSpace(meta.DefaultBranch)
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	resolvedRef := strings.TrimSpace(ref)
	if resolvedRef == "" {
		resolvedRef = defaultBranch
	}
	snapshot := &biz.RepoTektonSnapshot{
		DefaultBranch: defaultBranch,
		ResolvedRef:   resolvedRef,
	}

	treeURL := fmt.Sprintf("%s/projects/%s/repository/tree?ref=%s", apiBase, encodedProject, url.QueryEscape(resolvedRef))
	headers := gitlabHeaders(ep.Token)
	var entries []gitlabTreeEntry
	err = doGitJSON(ctx, target.client, http.MethodGet, treeURL+"&path="+tektonDirName+"&per_page=100", headers, nil, &entries)
	if err != nil && !errors.Is(err, biz.ErrNotFound) {
		return nil, err
	}
	// GitLab before 17.7 returned an empty array instead of 404 for a missing path.
	if len(entries) == 0 {
		return missingTektonDirectory(ctx, target.client, treeURL+"&per_page=1", headers, snapshot)
	}

	var fileNames []string
	for _, entry := range entries {
		if entry.Type != "" && entry.Type != "blob" {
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

	webBase := stripGitSuffixURL(meta.WebURL)
	if webBase == "" {
		webBase = stripGitSuffixURL(ep.RepoURL)
	}
	files := make([]biz.RawTektonFile, 0, len(fileNames))
	for _, name := range fileNames {
		rawFile, fileErr := fetchGitLabTektonFile(ctx, target.client, apiBase, encodedProject, webBase, name, resolvedRef, ep.Token)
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

func (gitlabDriver) readTektonFile(ctx context.Context, target gitCallTarget, ep biz.GitEndpoint, fileName, ref string) (*biz.RepoTektonSnapshot, *biz.RawTektonFile, error) {
	_, _, fullPath, err := parseRepoPath(ep.RepoURL)
	if err != nil {
		return nil, nil, err
	}
	apiBase := gitlabAPIBase(target.baseURL)
	encodedProject := url.PathEscape(fullPath)
	meta, err := fetchGitLabProject(ctx, target.client, apiBase, encodedProject, ep.Token)
	if err != nil {
		return nil, nil, err
	}
	defaultBranch := strings.TrimSpace(meta.DefaultBranch)
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	resolvedRef := strings.TrimSpace(ref)
	if resolvedRef == "" {
		resolvedRef = defaultBranch
	}
	webBase := stripGitSuffixURL(meta.WebURL)
	if webBase == "" {
		webBase = stripGitSuffixURL(ep.RepoURL)
	}
	rawFile, err := fetchGitLabTektonFile(ctx, target.client, apiBase, encodedProject, webBase, fileName, resolvedRef, ep.Token)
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

func fetchGitLabProject(ctx context.Context, client *http.Client, apiBase, encodedProject, token string) (*gitlabProjectResponse, error) {
	endpoint := fmt.Sprintf("%s/projects/%s", apiBase, encodedProject)
	var meta gitlabProjectResponse
	if err := doGitJSON(ctx, client, http.MethodGet, endpoint, gitlabHeaders(token), nil, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func fetchGitLabTektonFile(ctx context.Context, client *http.Client, apiBase, encodedProject, webBase, fileName, ref, token string) (*biz.RawTektonFile, error) {
	filePath := tektonDirName + "/" + fileName
	endpoint := fmt.Sprintf("%s/projects/%s/repository/files/%s?ref=%s", apiBase, encodedProject, url.PathEscape(filePath), url.QueryEscape(ref))
	var f gitlabFileResponse
	if err := doGitJSON(ctx, client, http.MethodGet, endpoint, gitlabHeaders(token), nil, &f); err != nil {
		return nil, err
	}
	rawYAML, err := decodeBase64Content(f.Content)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrGitUpstreamUnavailable, err)
	}
	commitSHA := strings.TrimSpace(f.LastCommitID)
	if commitSHA == "" {
		commitSHA = strings.TrimSpace(f.CommitID)
	}
	webURL := ""
	if webBase != "" {
		webURL = fmt.Sprintf("%s/-/blob/%s/%s", webBase, url.PathEscape(ref), filePath)
	}
	return &biz.RawTektonFile{
		FileName:  fileName,
		FilePath:  filePath,
		CommitSHA: commitSHA,
		WebURL:    webURL,
		RawYAML:   rawYAML,
	}, nil
}
