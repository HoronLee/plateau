package biz

import (
	"context"
	"fmt"
	"path"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/proto"
)

// ApplicationRepo abstracts stateless Kubernetes storage of Application CRs and cluster discovery checks.
type ApplicationRepo interface {
	HasLocation(locationID string) bool
	RepoConnectionExists(ctx context.Context, projectID, connectionID string) (bool, error)
	CreateApplication(ctx context.Context, name devopsv1.ApplicationName, app *devopsv1.Application) (*devopsv1.Application, error)
	GetApplication(ctx context.Context, name devopsv1.ApplicationName) (*devopsv1.Application, error)
	ListApplications(ctx context.Context, projectID string, query corecrud.ListQuery) (corecrud.ListResult[*devopsv1.Application], error)
	UpdateApplication(ctx context.Context, name devopsv1.ApplicationName, expectedEtag string, app *devopsv1.Application) (*devopsv1.Application, error)
	DeleteApplication(ctx context.Context, name devopsv1.ApplicationName, expectedEtag string, allowMissing, cascadeDeleteWorkloads bool) error
}

// ApplicationUsecase enforces Application validation, defaults, and cross-resource reference checks.
type ApplicationUsecase struct {
	repo ApplicationRepo
	cfg  *conf.Devops
}

// NewApplicationUsecase constructs ApplicationUsecase.
func NewApplicationUsecase(repo ApplicationRepo, cfg *conf.Devops) (*ApplicationUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("devops application usecase: repo is nil")
	}
	normCfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &ApplicationUsecase{repo: repo, cfg: normCfg}, nil
}

// CreateApplication validates and creates a CI-only, CD-only, or CI+CD Application.
func (uc *ApplicationUsecase) CreateApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
	prepared corecrud.PreparedCreate[*devopsv1.Application],
) (*devopsv1.Application, error) {
	if err := ValidateResourceID(name.Application, "application"); err != nil {
		return nil, err
	}
	desired, err := uc.normalizeAndValidate(ctx, name, prepared.Resource())
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateApplication(ctx, name, desired)
}

// GetApplication reads one Application by canonical name.
func (uc *ApplicationUsecase) GetApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
) (*devopsv1.Application, error) {
	return uc.repo.GetApplication(ctx, name)
}

// ListApplications paginates Applications belonging to a project.
func (uc *ApplicationUsecase) ListApplications(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.Application], error) {
	return uc.repo.ListApplications(ctx, projectID, query)
}

// UpdateApplication merges partial field updates with ETag concurrency control and re-validates references.
func (uc *ApplicationUsecase) UpdateApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
	prepared corecrud.PreparedUpdate[*devopsv1.Application],
) (*devopsv1.Application, error) {
	current, err := uc.repo.GetApplication(ctx, name)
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
	validated, err := uc.normalizeAndValidate(ctx, name, merged)
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateApplication(ctx, name, current.GetEtag(), validated)
}

// DeleteApplication removes an Application CR and optionally requests workload cascade cleanup.
func (uc *ApplicationUsecase) DeleteApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
	etag string,
	allowMissing bool,
	cascadeDeleteWorkloads bool,
) error {
	return uc.repo.DeleteApplication(ctx, name, etag, allowMissing, cascadeDeleteWorkloads)
}

func (uc *ApplicationUsecase) normalizeAndValidate(
	ctx context.Context,
	name devopsv1.ApplicationName,
	in *devopsv1.Application,
) (*devopsv1.Application, error) {
	if in == nil {
		return nil, InvalidSpecf("application is required")
	}

	displayName, err := normalizeDisplayName(in.GetDisplayName())
	if err != nil {
		return nil, err
	}

	out := &devopsv1.Application{
		Name: name.MustFormat(),
	}
	if displayName != "" {
		out.DisplayName = proto.String(displayName)
	}

	checkedConnections := make(map[string]bool)
	ensureConnection := func(connRef string) error {
		if err := ValidateResourceID(connRef, "connection_ref"); err != nil {
			return err
		}
		if checkedConnections[connRef] {
			return nil
		}
		exists, existsErr := uc.repo.RepoConnectionExists(ctx, name.Project, connRef)
		if existsErr != nil {
			return existsErr
		}
		if !exists {
			return fmt.Errorf("%w: %q", ErrConnectionNotFound, connRef)
		}
		checkedConnections[connRef] = true
		return nil
	}

	if src := in.GetSource(); src != nil {
		connRef := strings.TrimSpace(src.GetConnectionRef())
		if connRef == "" {
			return nil, InvalidSpecf("source.connection_ref is required when source is configured")
		}
		if err := ensureConnection(connRef); err != nil {
			return nil, err
		}
		ctxDir, err := normalizeRelativePath(src.GetContextDir(), false)
		if err != nil {
			return nil, InvalidSpecf("source.context_dir: %v", err)
		}
		out.Source = &devopsv1.SourceConfig{
			ConnectionRef: proto.String(connRef),
		}
		if ctxDir != "" {
			out.Source.ContextDir = proto.String(ctxDir)
		}
	}

	if art := in.GetArtifact(); art != nil && strings.TrimSpace(art.GetRepository()) != "" {
		repoPath := strings.TrimSpace(art.GetRepository())
		if strings.ContainsAny(repoPath, " \t\r\n") || strings.Contains(repoPath, "://") {
			return nil, InvalidSpecf("artifact.repository %q must be an OCI image repository path without scheme", repoPath)
		}
		out.Artifact = &devopsv1.ArtifactConfig{
			Repository: proto.String(strings.Trim(repoPath, "/")),
		}
	} else if out.Source != nil {
		defaultRepo := RegistryHost(uc.cfg) + "/" + name.Project + "/" + name.Application
		out.Artifact = &devopsv1.ArtifactConfig{
			Repository: proto.String(defaultRepo),
		}
	}

	if del := in.GetDelivery(); del != nil && len(del.GetTargets()) > 0 {
		seenEnv := make(map[string]struct{}, len(del.GetTargets()))
		targets := make([]*devopsv1.DeliveryTarget, 0, len(del.GetTargets()))
		for _, t := range del.GetTargets() {
			env := strings.TrimSpace(t.GetEnvironment())
			if err := ValidateResourceID(env, "delivery.target.environment"); err != nil {
				return nil, err
			}
			if _, dup := seenEnv[env]; dup {
				return nil, InvalidSpecf("duplicate delivery environment %q", env)
			}
			seenEnv[env] = struct{}{}

			loc := strings.TrimSpace(t.GetLocation())
			if loc == "" {
				loc = DefaultControlLocation
			}
			if !uc.repo.HasLocation(loc) {
				return nil, fmt.Errorf("%w: %q", ErrLocationNotFound, loc)
			}

			connRef := strings.TrimSpace(t.GetConnectionRef())
			if connRef == "" {
				return nil, InvalidSpecf("delivery target %q requires connection_ref", env)
			}
			if err := ensureConnection(connRef); err != nil {
				return nil, err
			}

			manifestPath, err := normalizeRelativePath(t.GetPath(), true)
			if err != nil {
				return nil, InvalidSpecf("delivery target %q path: %v", env, err)
			}

			revision := strings.TrimSpace(t.GetTargetRevision())
			if revision == "" {
				revision = "HEAD"
			}

			autoSync := true
			if t.AutoSync != nil {
				autoSync = t.GetAutoSync()
			}

			targets = append(targets, &devopsv1.DeliveryTarget{
				Environment:    proto.String(env),
				Location:       proto.String(loc),
				ConnectionRef:  proto.String(connRef),
				TargetRevision: proto.String(revision),
				Path:           proto.String(manifestPath),
				AutoSync:       proto.Bool(autoSync),
			})
		}
		out.Delivery = &devopsv1.DeliveryConfig{Targets: targets}
	}

	if out.Source == nil && (out.Delivery == nil || len(out.Delivery.GetTargets()) == 0) {
		return nil, InvalidSpecf("application must configure at least one of source (CI) or delivery.targets (CD)")
	}

	return out, nil
}

func normalizeRelativePath(raw string, required bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if required {
			return "", fmt.Errorf("path is required")
		}
		return "", nil
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("path %q must be relative", raw)
	}
	cleaned := path.Clean(trimmed)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("path %q must not traverse above repository root", raw)
	}
	return cleaned, nil
}
