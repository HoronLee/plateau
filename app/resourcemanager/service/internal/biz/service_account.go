package biz

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authz/openfga"
	crudv1 "github.com/Servora-Kit/servora/api/go/servora/crud/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	maxServiceAccountDisplayNameRunes = 100
	maxServiceAccountDescriptionRunes = 256
	oauthGrantClientCredentials       = "client_credentials"
)

var serviceAccountAccountIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

// ServiceAccountRepo defines persistence operations for project-scoped service accounts.
type ServiceAccountRepo interface {
	Create(ctx context.Context, orgID, projectID string, sa *resourcemanagerv1.ServiceAccount) (*resourcemanagerv1.ServiceAccount, error)
	Get(ctx context.Context, projectID, saID string) (*resourcemanagerv1.ServiceAccount, error)
	ListByIDs(ctx context.Context, saIDs []string) ([]*resourcemanagerv1.ServiceAccount, error)
	ListByProject(ctx context.Context, projectID string, query corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.ServiceAccount], error)
	ListActiveByProject(ctx context.Context, projectID string) ([]*resourcemanagerv1.ServiceAccount, error)
	Update(ctx context.Context, projectID, saID string, prepared corecrud.PreparedUpdate[*resourcemanagerv1.ServiceAccount], newEtag string) (*resourcemanagerv1.ServiceAccount, error)
	SetState(ctx context.Context, projectID, saID string, state resourcemanagerv1.ServiceAccountState, expectedEtag, newEtag string) (*resourcemanagerv1.ServiceAccount, error)
	HardDelete(ctx context.Context, saID string) error
	HardDeleteWithBindings(ctx context.Context, projectID, saID, expectedEtag string) (boundProjectIDs []string, err error)
}

// ServiceAccountUsecase orchestrates project-scoped service account lifecycle, Identity OAuth2 client credentials, and OpenFGA cleanup.
type ServiceAccountUsecase struct {
	repo             ServiceAccountRepo
	projects         ProjectRepo
	orgs             OrganizationRepo
	identityClients  identityv1.OAuthClientServiceClient
	authz            AuthzRepo
	authorizer       *openfga.Authorizer
	cloudAPIAudience string
}

// NewServiceAccountUsecase constructs ServiceAccountUsecase.
func NewServiceAccountUsecase(
	repo ServiceAccountRepo,
	projects ProjectRepo,
	orgs OrganizationRepo,
	identityClients identityv1.OAuthClientServiceClient,
	authz AuthzRepo,
	authorizer *openfga.Authorizer,
	jwtCfg *jwtconfpb.JwtAuthnConfig,
) (*ServiceAccountUsecase, error) {
	if repo == nil || projects == nil || orgs == nil || identityClients == nil || authz == nil || authorizer == nil {
		return nil, fmt.Errorf("resourcemanager service account usecase: required dependencies are nil")
	}
	audience := strings.TrimSpace(jwtCfg.GetAudience())
	if audience == "" {
		return nil, fmt.Errorf("resourcemanager service account usecase: jwt_authn.audience is required")
	}
	return &ServiceAccountUsecase{
		repo:             repo,
		projects:         projects,
		orgs:             orgs,
		identityClients:  identityClients,
		authz:            authz,
		authorizer:       authorizer,
		cloudAPIAudience: audience,
	}, nil
}

// CreateServiceAccount provisions a zero-privilege service account in an active project with 0 initial keys.
func (uc *ServiceAccountUsecase) CreateServiceAccount(
	ctx context.Context,
	actor security.Actor,
	projName resourcemanagerv1.ProjectName,
	accountID string,
	prepared corecrud.PreparedCreate[*resourcemanagerv1.ServiceAccount],
) (*resourcemanagerv1.ServiceAccount, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, projName.Project,
		RelationServiceManageServiceAccounts,
	); err != nil {
		return nil, err
	}
	accountID = strings.TrimSpace(accountID)
	if !serviceAccountAccountIDRe.MatchString(accountID) {
		return nil, fmt.Errorf("%w: account_id %q must match ^[a-z][a-z0-9-]{0,61}[a-z0-9]$", ErrInvalidArgument, accountID)
	}
	res := prepared.Resource()
	displayName, err := normalizeOptionalText(res.DisplayName, maxServiceAccountDisplayNameRunes, "display_name")
	if err != nil {
		return nil, err
	}
	description, err := normalizeOptionalText(res.Description, maxServiceAccountDescriptionRunes, "description")
	if err != nil {
		return nil, err
	}

	orgID, err := uc.requireMutableProject(ctx, projName.Project)
	if err != nil {
		return nil, err
	}
	saID, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	clientID := ServiceAccountClientIDPrefix + saID

	res.Name = resourcemanagerv1.NewServiceAccountName(projName.Project, saID).MustFormat()
	res.ServiceAccountId = saID
	res.Parent = projName.MustFormat()
	res.AccountId = accountID
	res.Oauth2ClientId = clientID
	res.DisplayName = displayName
	res.Description = description
	res.State = resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE
	res.Etag = etag

	created, err := uc.repo.Create(ctx, orgID, projName.Project, res)
	if err != nil {
		return nil, err
	}

	clientLabel := accountID
	if displayName != nil {
		clientLabel = *displayName
	}
	appType := identityv1.ApplicationType_APPLICATION_TYPE_WEB
	authMethod := identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC
	clientActorType := identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT
	if _, regErr := uc.identityClients.RegisterOAuthClient(ctx, &identityv1.RegisterOAuthClientRequest{
		OauthClientId:     clientID,
		SkipInitialSecret: true,
		OauthClient: &identityv1.OAuthClient{
			DisplayName:             &clientLabel,
			Description:             description,
			ApplicationType:         &appType,
			TokenEndpointAuthMethod: &authMethod,
			AllowedGrantTypes:       []string{oauthGrantClientCredentials},
			Audiences:               []string{uc.cloudAPIAudience},
			ActorType:               &clientActorType,
			SubjectId:               &saID,
		},
	}); regErr != nil {
		_ = uc.repo.HardDelete(context.WithoutCancel(ctx), saID)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, regErr)
	}

	return created, nil
}

// GetServiceAccount reads one service account solely from local PostgreSQL.
func (uc *ServiceAccountUsecase) GetServiceAccount(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountName,
) (*resourcemanagerv1.ServiceAccount, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, ProjectResourceType, name.Project,
		RelationServiceReadResourceManager,
	); err != nil {
		return nil, err
	}
	if err := ensureVisibleProject(ctx, uc.projects, uc.authorizer, actor, name.Project); err != nil {
		return nil, err
	}
	sa, err := uc.repo.Get(ctx, name.Project, name.ServiceAccount)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrServiceAccountNotFound
		}
		return nil, err
	}
	return sa, nil
}

// ListServiceAccounts lists service accounts under a project solely from local PostgreSQL.
func (uc *ServiceAccountUsecase) ListServiceAccounts(
	ctx context.Context,
	actor security.Actor,
	projName resourcemanagerv1.ProjectName,
	query corecrud.ListQuery,
) (corecrud.ListResult[*resourcemanagerv1.ServiceAccount], error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, ProjectResourceType, projName.Project,
		RelationServiceReadResourceManager,
	); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccount]{}, err
	}
	if err := ensureVisibleProject(ctx, uc.projects, uc.authorizer, actor, projName.Project); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccount]{}, err
	}
	return uc.repo.ListByProject(ctx, projName.Project, query)
}

// UpdateServiceAccount updates mutable metadata on a service account in an active project.
func (uc *ServiceAccountUsecase) UpdateServiceAccount(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountName,
	prepared corecrud.PreparedUpdate[*resourcemanagerv1.ServiceAccount],
) (*resourcemanagerv1.ServiceAccount, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := uc.requireMutableProject(ctx, name.Project); err != nil {
		return nil, err
	}
	res := prepared.Resource()
	if prepared.Has(resourcemanagerv1.ServiceAccountUpdateFields.DisplayName) {
		displayName, err := normalizeOptionalText(res.DisplayName, maxServiceAccountDisplayNameRunes, "display_name")
		if err != nil {
			return nil, err
		}
		res.DisplayName = displayName
	}
	if prepared.Has(resourcemanagerv1.ServiceAccountUpdateFields.Description) {
		description, err := normalizeOptionalText(res.Description, maxServiceAccountDescriptionRunes, "description")
		if err != nil {
			return nil, err
		}
		res.Description = description
	}
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	updated, err := uc.repo.Update(ctx, name.Project, name.ServiceAccount, prepared, newEtag)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrServiceAccountNotFound
		}
		return nil, err
	}
	return updated, nil
}

// DisableServiceAccount disables OAuth2 token issuance and marks the service account DISABLED.
func (uc *ServiceAccountUsecase) DisableServiceAccount(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountName,
	etag string,
) (*resourcemanagerv1.ServiceAccount, error) {
	return uc.changeState(ctx, actor, name, etag, resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_DISABLED)
}

// EnableServiceAccount re-enables OAuth2 token issuance and marks the service account ACTIVE.
func (uc *ServiceAccountUsecase) EnableServiceAccount(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountName,
	etag string,
) (*resourcemanagerv1.ServiceAccount, error) {
	return uc.changeState(ctx, actor, name, etag, resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE)
}

func (uc *ServiceAccountUsecase) changeState(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountName,
	etag string,
	target resourcemanagerv1.ServiceAccountState,
) (*resourcemanagerv1.ServiceAccount, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := uc.requireMutableProject(ctx, name.Project); err != nil {
		return nil, err
	}
	current, err := uc.repo.Get(ctx, name.Project, name.ServiceAccount)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrServiceAccountNotFound
		}
		return nil, err
	}
	trimmedEtag := strings.TrimSpace(etag)
	if trimmedEtag != "" && current.GetEtag() != trimmedEtag {
		return nil, ErrEtagMismatch
	}
	if current.GetState() == target {
		return current, nil
	}

	clientName := identityv1.NewOAuthClientName(current.GetOauth2ClientId()).MustFormat()
	if target == resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_DISABLED {
		if _, err := uc.identityClients.DisableOAuthClient(ctx, &identityv1.DisableOAuthClientRequest{Name: clientName}); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
		}
	} else {
		if _, err := uc.identityClients.EnableOAuthClient(ctx, &identityv1.EnableOAuthClientRequest{Name: clientName}); err != nil && !identityv1.IsClientErrorReasonInvalidState(err) {
			return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
		}
	}

	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	updated, err := uc.repo.SetState(ctx, name.Project, name.ServiceAccount, target, current.GetEtag(), newEtag)
	if err != nil {
		cleanupCtx := context.WithoutCancel(ctx)
		if target == resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_DISABLED {
			_, _ = uc.identityClients.EnableOAuthClient(cleanupCtx, &identityv1.EnableOAuthClientRequest{Name: clientName})
		} else {
			_, _ = uc.identityClients.DisableOAuthClient(cleanupCtx, &identityv1.DisableOAuthClientRequest{Name: clientName})
		}
		if errors.Is(err, ErrNotFound) {
			return nil, ErrServiceAccountNotFound
		}
		return nil, err
	}
	return updated, nil
}

// DeleteServiceAccount permanently deletes the OAuth2 client in Identity, deletes the service account and all same-org project bindings in PostgreSQL, and removes OpenFGA project role tuples.
func (uc *ServiceAccountUsecase) DeleteServiceAccount(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountName,
	etag string,
) error {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return err
	}
	if _, err := uc.requireMutableProject(ctx, name.Project); err != nil {
		return err
	}
	current, err := uc.repo.Get(ctx, name.Project, name.ServiceAccount)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrServiceAccountNotFound
		}
		return err
	}
	trimmedEtag := strings.TrimSpace(etag)
	if trimmedEtag != "" && current.GetEtag() != trimmedEtag {
		return ErrEtagMismatch
	}

	clientName := identityv1.NewOAuthClientName(current.GetOauth2ClientId()).MustFormat()
	if _, err := uc.identityClients.DeleteOAuthClient(ctx, &identityv1.DeleteOAuthClientRequest{
		Name: clientName,
	}); err != nil && !identityv1.IsClientErrorReasonNotFound(err) {
		return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}

	boundProjectIDs, err := uc.repo.HardDeleteWithBindings(ctx, name.Project, name.ServiceAccount, current.GetEtag())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrServiceAccountNotFound
		}
		return err
	}
	if len(boundProjectIDs) > 0 {
		if syncErr := uc.authz.RemoveProjectRoles(
			ctx,
			resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT,
			name.ServiceAccount,
			boundProjectIDs...,
		); syncErr != nil {
			return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
		}
	}
	return nil
}

// GetServiceAccountKey retrieves non-sensitive metadata for one key of a service account.
func (uc *ServiceAccountUsecase) GetServiceAccountKey(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountKeyName,
) (*resourcemanagerv1.ServiceAccountKey, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, ProjectResourceType, name.Project,
		RelationServiceReadResourceManager,
	); err != nil {
		return nil, err
	}
	if err := ensureVisibleProject(ctx, uc.projects, uc.authorizer, actor, name.Project); err != nil {
		return nil, err
	}
	sa, err := uc.repo.Get(ctx, name.Project, name.ServiceAccount)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrServiceAccountNotFound
		}
		return nil, err
	}
	oauthClient, err := uc.identityClients.GetOAuthClient(ctx, &identityv1.GetOAuthClientRequest{
		Name: identityv1.NewOAuthClientName(sa.GetOauth2ClientId()).MustFormat(),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	for _, s := range oauthClient.GetSecrets() {
		if s.GetSecretId() == name.Key {
			return mapOAuthSecretToKey(name.Project, name.ServiceAccount, s), nil
		}
	}
	return nil, ErrKeyNotFound
}

// ListServiceAccountKeys lists non-sensitive key metadata for a service account with deterministic cursor pagination.
func (uc *ServiceAccountUsecase) ListServiceAccountKeys(
	ctx context.Context,
	actor security.Actor,
	saName resourcemanagerv1.ServiceAccountName,
	query corecrud.ListQuery,
) (corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey], error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, ProjectResourceType, saName.Project,
		RelationServiceReadResourceManager,
	); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey]{}, err
	}
	if err := ensureVisibleProject(ctx, uc.projects, uc.authorizer, actor, saName.Project); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey]{}, err
	}
	sa, err := uc.repo.Get(ctx, saName.Project, saName.ServiceAccount)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey]{}, ErrServiceAccountNotFound
		}
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey]{}, err
	}

	fingerprint := corecrud.ComputeContextFingerprint(corecrud.ContextFingerprintInput{
		ResourceType:     query.ResourceType(),
		Collection:       query.Collection(),
		ScopeFingerprint: []byte("resourcemanager.service_account_keys.v1:" + sa.GetServiceAccountId()),
	})
	var afterKeyID string
	if payload := query.PageTokenPayload(); payload != nil {
		cursors, err := corecrud.ValidatePageTokenPayload(payload, fingerprint, []corecrud.CursorSpec{
			{Key: "key_id", LogicalType: corecrud.LogicalString},
		})
		if err != nil {
			return corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey]{}, err
		}
		afterKeyID, _ = cursors[0].StringValue()
	}

	oauthClient, err := uc.identityClients.GetOAuthClient(ctx, &identityv1.GetOAuthClientRequest{
		Name: identityv1.NewOAuthClientName(sa.GetOauth2ClientId()).MustFormat(),
	})
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey]{}, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}

	secrets := oauthClient.GetSecrets()
	keys := make([]*resourcemanagerv1.ServiceAccountKey, len(secrets))
	for i, s := range secrets {
		keys[i] = mapOAuthSecretToKey(saName.Project, saName.ServiceAccount, s)
	}
	slices.SortFunc(keys, func(a, b *resourcemanagerv1.ServiceAccountKey) int {
		if tCmp := b.GetCreateTime().AsTime().Compare(a.GetCreateTime().AsTime()); tCmp != 0 {
			return tCmp
		}
		return cmp.Compare(a.GetKeyId(), b.GetKeyId())
	})

	start := 0
	if afterKeyID != "" {
		idx := slices.IndexFunc(keys, func(k *resourcemanagerv1.ServiceAccountKey) bool {
			return k.GetKeyId() == afterKeyID
		})
		if idx < 0 {
			start = len(keys)
		} else {
			start = idx + 1
		}
	}

	remaining := keys[start:]
	limit := int(query.PageSize())
	var (
		page          []*resourcemanagerv1.ServiceAccountKey
		nextPageToken string
	)
	if len(remaining) > limit {
		page = remaining[:limit]
		lastKey := page[len(page)-1]
		nextPageToken, err = query.EncodePageToken(fingerprint, []*crudv1.CursorValue{
			{Value: &crudv1.CursorValue_StringValue{StringValue: lastKey.GetKeyId()}},
		})
		if err != nil {
			return corecrud.ListResult[*resourcemanagerv1.ServiceAccountKey]{}, err
		}
	} else {
		page = remaining
	}

	return corecrud.NewListResult(query, page, nextPageToken, nil)
}

// IssueServiceAccountKey creates a new OAuth2 client secret in Identity and returns the key metadata plus one-time plaintext secret.
func (uc *ServiceAccountUsecase) IssueServiceAccountKey(
	ctx context.Context,
	actor security.Actor,
	saName resourcemanagerv1.ServiceAccountName,
	displayName string,
	expiresTime *timestamppb.Timestamp,
) (*resourcemanagerv1.ServiceAccountKey, string, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, saName.Project,
		RelationServiceManageServiceAccounts,
	); err != nil {
		return nil, "", err
	}
	trimmedLabel := strings.TrimSpace(displayName)
	if utf8.RuneCountInString(trimmedLabel) > maxServiceAccountDisplayNameRunes {
		return nil, "", fmt.Errorf("%w: display_name must not exceed %d characters", ErrInvalidArgument, maxServiceAccountDisplayNameRunes)
	}
	if expiresTime != nil {
		if err := expiresTime.CheckValid(); err != nil || !expiresTime.AsTime().After(time.Now()) {
			return nil, "", ErrInvalidKeyExpiration
		}
	}
	if _, err := uc.requireMutableProject(ctx, saName.Project); err != nil {
		return nil, "", err
	}
	sa, err := uc.repo.Get(ctx, saName.Project, saName.ServiceAccount)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, "", ErrServiceAccountNotFound
		}
		return nil, "", err
	}

	resp, err := uc.identityClients.CreateOAuthClientSecret(ctx, &identityv1.CreateOAuthClientSecretRequest{
		Name:        identityv1.NewOAuthClientName(sa.GetOauth2ClientId()).MustFormat(),
		SecretName:  trimmedLabel,
		ExpiresTime: expiresTime,
	})
	if err != nil {
		switch {
		case identityv1.IsClientErrorReasonSecretLimitExceeded(err):
			return nil, "", ErrKeyLimitExceeded
		case identityv1.IsClientErrorReasonInvalidConfig(err):
			return nil, "", ErrInvalidKeyExpiration
		default:
			return nil, "", fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
		}
	}
	return mapOAuthSecretToKey(saName.Project, saName.ServiceAccount, resp.GetSecret()), resp.GetSecretValue(), nil
}

// DeleteServiceAccountKey revokes and deletes one key of a service account (allowing 0 remaining active keys).
func (uc *ServiceAccountUsecase) DeleteServiceAccountKey(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ServiceAccountKeyName,
) error {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, name.Project,
		RelationServiceManageServiceAccounts,
	); err != nil {
		return err
	}
	if _, err := uc.requireMutableProject(ctx, name.Project); err != nil {
		return err
	}
	sa, err := uc.repo.Get(ctx, name.Project, name.ServiceAccount)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrServiceAccountNotFound
		}
		return err
	}
	if _, err := uc.identityClients.DeleteOAuthClientSecret(ctx, &identityv1.DeleteOAuthClientSecretRequest{
		Name:     identityv1.NewOAuthClientName(sa.GetOauth2ClientId()).MustFormat(),
		SecretId: name.Key,
	}); err != nil {
		if identityv1.IsClientErrorReasonNotFound(err) {
			return ErrKeyNotFound
		}
		return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return nil
}

func (uc *ServiceAccountUsecase) requireMutableProject(ctx context.Context, projectID string) (string, error) {
	proj, err := uc.projects.Get(ctx, projectID, true)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", ErrProjectNotFound
		}
		return "", err
	}
	parentName, err := resourcemanagerv1.ParseOrganizationName(proj.GetParent())
	if err != nil {
		return "", err
	}
	if _, err := loadActiveUnfrozenOrg(ctx, uc.orgs, parentName.Organization); err != nil {
		if errors.Is(err, ErrOrganizationNotFound) {
			return "", ErrProjectNotFound
		}
		return "", err
	}
	if proj.GetDeleteTime() != nil {
		return "", ErrProjectDeleted
	}
	return parentName.Organization, nil
}

func normalizeOptionalText(raw *string, maxRunes int, fieldName string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > maxRunes {
		return nil, fmt.Errorf("%w: %s must not exceed %d characters", ErrInvalidArgument, fieldName, maxRunes)
	}
	return &trimmed, nil
}

func mapOAuthSecretToKey(projectID, saID string, s *identityv1.OAuthClientSecret) *resourcemanagerv1.ServiceAccountKey {
	return &resourcemanagerv1.ServiceAccountKey{
		Name:         resourcemanagerv1.NewServiceAccountKeyName(projectID, saID, s.GetSecretId()).MustFormat(),
		KeyId:        s.GetSecretId(),
		DisplayName:  s.GetName(),
		SecretPrefix: s.GetSecretPrefix(),
		ExpiresTime:  s.GetExpiresTime(),
		LastUsedTime: s.GetLastUsedTime(),
		CreateTime:   s.GetCreateTime(),
	}
}

// ServiceAccountStateToStorage converts ServiceAccountState to its storage string.
func ServiceAccountStateToStorage(state resourcemanagerv1.ServiceAccountState) (string, error) {
	switch state {
	case resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE:
		return ServiceAccountStateActive, nil
	case resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_DISABLED:
		return ServiceAccountStateDisabled, nil
	default:
		return "", fmt.Errorf("%w: unsupported service account state %v", ErrInvalidArgument, state)
	}
}

// ServiceAccountStateFromStorage converts a stored state string to ServiceAccountState.
func ServiceAccountStateFromStorage(raw string) (resourcemanagerv1.ServiceAccountState, error) {
	switch raw {
	case ServiceAccountStateActive:
		return resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE, nil
	case ServiceAccountStateDisabled:
		return resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_DISABLED, nil
	default:
		return resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_UNSPECIFIED, fmt.Errorf("unknown stored service account state %q", raw)
	}
}
