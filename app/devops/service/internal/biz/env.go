package biz

import (
	"context"
	"fmt"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// EnvRepo abstracts stateless Kubernetes storage of Env CRs and location capability checks.
type EnvRepo interface {
	HasLocation(locationID string) bool
	CreateEnv(ctx context.Context, name devopsv1.EnvName, env *devopsv1.Env) (*devopsv1.Env, error)
	GetEnv(ctx context.Context, name devopsv1.EnvName) (*devopsv1.Env, error)
	ListEnvs(ctx context.Context, projectID string, query corecrud.ListQuery) (corecrud.ListResult[*devopsv1.Env], error)
	UpdateEnv(ctx context.Context, name devopsv1.EnvName, expectedEtag string, env *devopsv1.Env) (*devopsv1.Env, error)
	DeleteEnv(ctx context.Context, name devopsv1.EnvName, expectedEtag string, allowMissing bool) error
}

// EnvUsecase enforces Env validation, immutability, and reference-safe deletion.
type EnvUsecase struct {
	repo EnvRepo
}

// NewEnvUsecase constructs EnvUsecase.
func NewEnvUsecase(repo EnvRepo) (*EnvUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("devops env usecase: repo is nil")
	}
	return &EnvUsecase{repo: repo}, nil
}

// CreateEnv validates and creates a project-scoped deployment Env.
func (uc *EnvUsecase) CreateEnv(
	ctx context.Context,
	name devopsv1.EnvName,
	prepared corecrud.PreparedCreate[*devopsv1.Env],
) (*devopsv1.Env, error) {
	if err := ValidateResourceID(name.Env, "env"); err != nil {
		return nil, err
	}
	desired, err := uc.normalizeCreate(name, prepared.Resource())
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateEnv(ctx, name, desired)
}

// GetEnv reads one Env by canonical resource name.
func (uc *EnvUsecase) GetEnv(
	ctx context.Context,
	name devopsv1.EnvName,
) (*devopsv1.Env, error) {
	return uc.repo.GetEnv(ctx, name)
}

// ListEnvs paginates Envs belonging to a project.
func (uc *EnvUsecase) ListEnvs(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.Env], error) {
	return uc.repo.ListEnvs(ctx, projectID, query)
}

// UpdateEnv applies partial mutable updates (display_name) while enforcing ETag and immutable location.
func (uc *EnvUsecase) UpdateEnv(
	ctx context.Context,
	name devopsv1.EnvName,
	prepared corecrud.PreparedUpdate[*devopsv1.Env],
) (*devopsv1.Env, error) {
	current, err := uc.repo.GetEnv(ctx, name)
	if err != nil {
		return nil, err
	}
	if expected := prepared.Etag(); expected != "" && current.GetEtag() != expected {
		return nil, ErrEtagMismatch
	}

	merged, err := prepared.ApplyTo(current)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(merged.GetLocation()) != strings.TrimSpace(current.GetLocation()) {
		return nil, InvalidSpecf("location is immutable after creation")
	}
	displayName, err := normalizeDisplayName(merged.GetDisplayName())
	if err != nil {
		return nil, err
	}

	desired := &devopsv1.Env{
		Name:     name.MustFormat(),
		Location: new(current.GetLocation()),
	}
	if displayName != "" {
		desired.DisplayName = new(displayName)
	}
	return uc.repo.UpdateEnv(ctx, name, current.GetEtag(), desired)
}

// DeleteEnv deletes an unreferenced Env CR.
func (uc *EnvUsecase) DeleteEnv(
	ctx context.Context,
	name devopsv1.EnvName,
	etag string,
	allowMissing bool,
) error {
	return uc.repo.DeleteEnv(ctx, name, etag, allowMissing)
}

func (uc *EnvUsecase) normalizeCreate(
	name devopsv1.EnvName,
	in *devopsv1.Env,
) (*devopsv1.Env, error) {
	if in == nil {
		return nil, InvalidSpecf("env is required")
	}
	displayName, err := normalizeDisplayName(in.GetDisplayName())
	if err != nil {
		return nil, err
	}
	loc := strings.TrimSpace(in.GetLocation())
	if loc == "" {
		return nil, InvalidSpecf("location is required")
	}
	if !uc.repo.HasLocation(loc) {
		return nil, fmt.Errorf("%w: %q", ErrLocationNotFound, loc)
	}

	out := &devopsv1.Env{
		Name:     name.MustFormat(),
		Location: new(loc),
	}
	if displayName != "" {
		out.DisplayName = new(displayName)
	}
	return out, nil
}
