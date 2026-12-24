package biz

import (
	"context"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
)

// GitEndpoint carries internal normalized connection coordinates and optional decrypted credentials
// for in-process Git provider API calls without exposing secrets on public Protobuf contracts.
type GitEndpoint struct {
	Provider    string
	ProviderURL string
	RepoURL     string
	Username    string
	Token       string
}

// RawTektonFile carries one .tekton/*.{yaml,yml} file snapshot returned by a Git provider driver.
type RawTektonFile struct {
	FileName  string
	FilePath  string
	CommitSHA string
	WebURL    string
	RawYAML   string
}

// RepoTektonSnapshot summarizes the resolved Git reference and .tekton/ directory state for one repository.
type RepoTektonSnapshot struct {
	DefaultBranch string
	ResolvedRef   string
	DirState      devopsv1.TektonDirectoryState
	DirMessage    string
	Files         []RawTektonFile
}

// GitProvider abstracts read-only repository discovery, idempotent PaC webhook management,
// and .tekton/ pipeline file inspection across Forgejo/Gitea, GitHub, and GitLab.
type GitProvider interface {
	ListAccessibleRepos(ctx context.Context, ep GitEndpoint, query string) ([]*devopsv1.DiscoveredRepo, error)
	EnsureWebhook(ctx context.Context, ep GitEndpoint, targetURL, secret string) error
	ReadTektonFiles(ctx context.Context, ep GitEndpoint, ref string) (*RepoTektonSnapshot, error)
	ReadTektonFile(ctx context.Context, ep GitEndpoint, fileName, ref string) (*RepoTektonSnapshot, *RawTektonFile, error)
}
