package data

import (
	"context"
	"fmt"
	"slices"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/authflow"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthaccesstoken"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthauthorizationcode"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthclient"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthclientsecret"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthconsent"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthtokensession"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oidcauthorizationrequest"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
	"github.com/Servora-Kit/plateau/security"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var listOAuthClientsScope = []byte("identity.oauth_clients.v1:all")

type oauthClientRepository struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.OAuthClient]
	mapper     *crudmapper.ResourceMapper[*identityv1.OAuthClient, entmodel.OAuthClient]
	clear      *entcrud.ClearHelper
}

// NewOAuthClientRepository constructs the Ent-backed OAuthClientRepo adapter.
func NewOAuthClientRepository(data *Data) (biz.OAuthClientRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("oauth client repository: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.OAuthClient](
		entcrud.Columns(oauthclient.ValidColumn),
		entcrud.Bind(identityv1.OAuthClientFields.ClientId, oauthclient.FieldID).Filter().Order(),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.OAuthClientFields.Source, oauthclient.FieldSource).Filter().Order(),
			biz.ClientSourceToStorage,
			biz.ClientSourceFromStorage,
		),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.OAuthClientFields.Status, oauthclient.FieldStatus).Filter().Order(),
			biz.ClientStatusToStorage,
			biz.ClientStatusFromStorage,
		),
		entcrud.Bind(identityv1.OAuthClientFields.DisplayName, oauthclient.FieldDisplayName).Filter().Order(),
		entcrud.Bind(identityv1.OAuthClientFields.Description, oauthclient.FieldDescription).Filter().Order().Nullable(),
		entcrud.Bind(identityv1.OAuthClientFields.LogoUri, oauthclient.FieldLogoURI).Filter().Order().Nullable(),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.OAuthClientFields.ApplicationType, oauthclient.FieldApplicationType).Filter().Order(),
			biz.ApplicationTypeToStorage,
			biz.ApplicationTypeFromStorage,
		),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.OAuthClientFields.TokenEndpointAuthMethod, oauthclient.FieldTokenEndpointAuthMethod).Filter().Order(),
			biz.AuthMethodToStorage,
			biz.AuthMethodFromStorage,
		),
		entcrud.Bind(identityv1.OAuthClientFields.Trusted, oauthclient.FieldTrusted).Filter().Order(),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.OAuthClientFields.ActorType, oauthclient.FieldActorType).Filter().Order(),
			biz.ClientActorTypeToStorage,
			biz.ClientActorTypeFromStorage,
		),
		entcrud.Bind(identityv1.OAuthClientFields.SubjectId, oauthclient.FieldSubjectID).Filter().Order().Nullable(),
		entcrud.Bind(identityv1.OAuthClientFields.CreateTime, oauthclient.FieldCreateTime).Filter().Order(),
		entcrud.Bind(identityv1.OAuthClientFields.UpdateTime, oauthclient.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(identityv1.OAuthClientFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](oauthclient.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build OAuthClient list fields: %w", err)
	}
	resourceMapper, err := newOAuthClientResourceMapper()
	if err != nil {
		return nil, err
	}
	clear, err := entcrud.NewClearHelper(
		entcrud.RenameClear(identityv1.OAuthClientUpdateFields.Description, oauthclient.FieldDescription),
		entcrud.RenameClear(identityv1.OAuthClientUpdateFields.LogoUri, oauthclient.FieldLogoURI),
		entcrud.ClearValue(identityv1.OAuthClientUpdateFields.Trusted, false),
	)
	if err != nil {
		return nil, fmt.Errorf("build OAuthClient Clear helper: %w", err)
	}
	return &oauthClientRepository{
		ent:        data.ent,
		listFields: listFields,
		mapper:     resourceMapper,
		clear:      clear,
	}, nil
}

func newOAuthClientResourceMapper() (*crudmapper.ResourceMapper[*identityv1.OAuthClient, entmodel.OAuthClient], error) {
	resourceMapper, err := crudmapper.NewResourceMapper[*identityv1.OAuthClient, entmodel.OAuthClient](
		crudmapper.WithEnum(biz.ClientSourceFromStorage),
		crudmapper.WithEnum(biz.ClientStatusFromStorage),
		crudmapper.WithEnum(biz.ApplicationTypeFromStorage),
		crudmapper.WithEnum(biz.AuthMethodFromStorage),
		crudmapper.WithEnum(biz.ClientActorTypeFromStorage),
		crudmapper.WithFieldMapping("ID", identityv1.OAuthClientFields.ClientId),
		crudmapper.WithFieldMapping("LogoURI", identityv1.OAuthClientFields.LogoUri),
		crudmapper.WithFieldMapping("SubjectID", identityv1.OAuthClientFields.SubjectId),
		crudmapper.WithResourceName(func(value *entmodel.OAuthClient) (string, error) {
			return identityv1.NewOAuthClientName(value.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build OAuthClient resource mapper: %w", err)
	}
	return resourceMapper, nil
}

func (repo *oauthClientRepository) Create(
	ctx context.Context,
	resource *identityv1.OAuthClient,
	initialSecret *identityv1.OAuthClientSecret,
	secretHash string,
	now time.Time,
) (*identityv1.OAuthClient, error) {
	now = now.UTC()
	appType, err := biz.ApplicationTypeToStorage(resource.GetApplicationType())
	if err != nil {
		return nil, err
	}
	authMethod, err := biz.AuthMethodToStorage(resource.GetTokenEndpointAuthMethod())
	if err != nil {
		return nil, err
	}
	actorTypeEnum := resource.GetActorType()
	if actorTypeEnum == identityv1.ClientActorType_CLIENT_ACTOR_TYPE_UNSPECIFIED {
		actorTypeEnum = identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE
	}
	actorType, err := biz.ClientActorTypeToStorage(actorTypeEnum)
	if err != nil {
		return nil, err
	}
	etag, err := biz.NewID()
	if err != nil {
		return nil, err
	}

	var projected *identityv1.OAuthClient
	err = inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		saved, err := tx.OAuthClient.Create().
			SetID(resource.GetClientId()).
			SetSource(biz.ClientSourceDynamic).
			SetStatus(biz.ClientStatusActive).
			SetDisplayName(resource.GetDisplayName()).
			SetNillableDescription(resource.Description).
			SetNillableLogoURI(resource.LogoUri).
			SetApplicationType(appType).
			SetTokenEndpointAuthMethod(authMethod).
			SetRedirectUris(slices.Concat([]string{}, resource.GetRedirectUris())).
			SetPostLogoutRedirectUris(slices.Concat([]string{}, resource.GetPostLogoutRedirectUris())).
			SetAllowedGrantTypes(slices.Concat([]string{}, resource.GetAllowedGrantTypes())).
			SetAllowedResponseTypes(slices.Concat([]string{}, resource.GetAllowedResponseTypes())).
			SetAllowedScopes(slices.Concat([]string{}, resource.GetAllowedScopes())).
			SetAudiences(slices.Concat([]string{}, resource.GetAudiences())).
			SetTrusted(resource.GetTrusted()).
			SetActorType(actorType).
			SetNillableSubjectID(resource.SubjectId).
			SetEtag(etag).
			SetCreateTime(now).
			SetUpdateTime(now).
			Save(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if initialSecret != nil {
			secBuilder := tx.OAuthClientSecret.Create().
				SetID(initialSecret.GetSecretId()).
				SetClientID(saved.ID).
				SetName(initialSecret.GetName()).
				SetSecretPrefix(initialSecret.GetSecretPrefix()).
				SetSecretHash(secretHash).
				SetCreateTime(now)
			if initialSecret.GetExpiresTime() != nil {
				secBuilder.SetExpiresTime(initialSecret.GetExpiresTime().AsTime().UTC())
			}
			if _, err := secBuilder.Save(ctx); err != nil {
				return translateEntError(err)
			}
		}
		var projErr error
		projected, projErr = repo.projectOAuthClient(ctx, tx.Client(), saved)
		return projErr
	})
	if err != nil {
		return nil, err
	}
	return projected, nil
}

func (repo *oauthClientRepository) Get(ctx context.Context, clientID string) (*identityv1.OAuthClient, error) {
	entity, err := repo.ent.OAuthClient.Get(ctx, clientID)
	if err != nil {
		return nil, translateEntError(err)
	}
	return repo.projectOAuthClient(ctx, repo.ent, entity)
}

func (repo *oauthClientRepository) List(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*identityv1.OAuthClient], error) {
	result, err := entcrud.List(ctx, repo.ent.OAuthClient.Query(), query, repo.listFields, listOAuthClientsScope)
	if err != nil {
		return corecrud.ListResult[*identityv1.OAuthClient]{}, translateEntError(err)
	}
	resources, err := projectOAuthClientsWithClient(ctx, repo.ent, repo.mapper, result.Items())
	if err != nil {
		return corecrud.ListResult[*identityv1.OAuthClient]{}, err
	}
	return corecrud.MapListResult(result, resources), nil
}

func (repo *oauthClientRepository) Update(
	ctx context.Context,
	clientID string,
	resource *identityv1.OAuthClient,
	mask *fieldmaskpb.FieldMask,
	expectedEtag string,
	now time.Time,
) (*identityv1.OAuthClient, error) {
	now = now.UTC()
	etag, err := biz.NewID()
	if err != nil {
		return nil, err
	}

	var projected *identityv1.OAuthClient
	err = inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockOAuthClient(ctx, tx, clientID)
		if err != nil {
			return err
		}
		if current.Source == biz.ClientSourceStatic {
			return biz.ErrStaticClientImmutable
		}
		if current.Etag != expectedEtag {
			return biz.ErrMutationMiss
		}

		builder := tx.OAuthClient.UpdateOneID(clientID).Where(oauthclient.EtagEQ(expectedEtag))
		if err := repo.clear.Apply(resource, mask, builder.Mutation()); err != nil {
			return fmt.Errorf("apply OAuthClient Clear intents: %w", err)
		}

		effectiveAuthMethod := current.TokenEndpointAuthMethod
		for _, path := range mask.GetPaths() {
			switch path {
			case identityv1.OAuthClientFields.DisplayName.String():
				if resource.DisplayName != nil {
					builder.SetDisplayName(resource.GetDisplayName())
				}
			case identityv1.OAuthClientFields.Description.String():
				if resource.Description != nil {
					builder.SetDescription(resource.GetDescription())
				}
			case identityv1.OAuthClientFields.LogoUri.String():
				if resource.LogoUri != nil {
					builder.SetLogoURI(resource.GetLogoUri())
				}
			case identityv1.OAuthClientFields.TokenEndpointAuthMethod.String():
				if resource.TokenEndpointAuthMethod != nil {
					authMethod, convErr := biz.AuthMethodToStorage(resource.GetTokenEndpointAuthMethod())
					if convErr != nil {
						return convErr
					}
					builder.SetTokenEndpointAuthMethod(authMethod)
					effectiveAuthMethod = authMethod
				}
			case identityv1.OAuthClientFields.RedirectUris.String():
				builder.SetRedirectUris(slices.Concat([]string{}, resource.GetRedirectUris()))
			case identityv1.OAuthClientFields.PostLogoutRedirectUris.String():
				builder.SetPostLogoutRedirectUris(slices.Concat([]string{}, resource.GetPostLogoutRedirectUris()))
			case identityv1.OAuthClientFields.AllowedGrantTypes.String():
				builder.SetAllowedGrantTypes(slices.Concat([]string{}, resource.GetAllowedGrantTypes()))
			case identityv1.OAuthClientFields.AllowedResponseTypes.String():
				builder.SetAllowedResponseTypes(slices.Concat([]string{}, resource.GetAllowedResponseTypes()))
			case identityv1.OAuthClientFields.AllowedScopes.String():
				builder.SetAllowedScopes(slices.Concat([]string{}, resource.GetAllowedScopes()))
			case identityv1.OAuthClientFields.Audiences.String():
				builder.SetAudiences(slices.Concat([]string{}, resource.GetAudiences()))
			case identityv1.OAuthClientFields.Trusted.String():
				if resource.Trusted != nil {
					builder.SetTrusted(resource.GetTrusted())
				}
			}
		}

		if effectiveAuthMethod != biz.AuthMethodNone && current.ActorType != string(security.ActorTypeServiceAccount) {
			activeSecrets, countErr := tx.OAuthClientSecret.Query().
				Where(
					oauthclientsecret.ClientIDEQ(clientID),
					oauthclientsecret.Or(
						oauthclientsecret.ExpiresTimeIsNil(),
						oauthclientsecret.ExpiresTimeGT(now),
					),
				).
				Count(ctx)
			if countErr != nil {
				return translateEntError(countErr)
			}
			if activeSecrets == 0 {
				return fmt.Errorf("%w: confidential client requires at least one active secret", biz.ErrInvalidClientConfig)
			}
		}

		updated, err := builder.SetEtag(etag).SetUpdateTime(now).Save(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return biz.ErrMutationMiss
			}
			return translateEntError(err)
		}
		if effectiveAuthMethod == biz.AuthMethodNone && current.TokenEndpointAuthMethod != biz.AuthMethodNone {
			if _, err := tx.OAuthClientSecret.Delete().Where(oauthclientsecret.ClientIDEQ(clientID)).Exec(ctx); err != nil {
				return translateEntError(err)
			}
		}
		var projErr error
		projected, projErr = repo.projectOAuthClient(ctx, tx.Client(), updated)
		return projErr
	})
	if err != nil {
		return nil, err
	}
	return projected, nil
}

func (repo *oauthClientRepository) UpdateStatus(
	ctx context.Context,
	clientID, expectedEtag string,
	status identityv1.ClientStatus,
	now time.Time,
) (*identityv1.OAuthClient, error) {
	targetStatus, err := biz.ClientStatusToStorage(status)
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	etag, err := biz.NewID()
	if err != nil {
		return nil, err
	}

	var projected *identityv1.OAuthClient
	err = inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockOAuthClient(ctx, tx, clientID)
		if err != nil {
			return err
		}
		if current.Source == biz.ClientSourceStatic {
			return biz.ErrStaticClientImmutable
		}
		if targetStatus == biz.ClientStatusActive && current.Status != biz.ClientStatusDisabled {
			return biz.ErrClientInvalidState
		}
		if current.Etag != expectedEtag {
			return biz.ErrMutationMiss
		}
		updated, err := tx.OAuthClient.UpdateOneID(clientID).
			Where(oauthclient.EtagEQ(expectedEtag)).
			SetStatus(targetStatus).
			SetEtag(etag).
			SetUpdateTime(now).
			Save(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return biz.ErrMutationMiss
			}
			return translateEntError(err)
		}
		if targetStatus == biz.ClientStatusDisabled {
			if err := cascadeRevokeClientTx(ctx, tx, clientID, false, now); err != nil {
				return err
			}
		}
		var projErr error
		projected, projErr = repo.projectOAuthClient(ctx, tx.Client(), updated)
		return projErr
	})
	if err != nil {
		return nil, err
	}
	return projected, nil
}

func (repo *oauthClientRepository) Delete(ctx context.Context, clientID, expectedEtag string, now time.Time) error {
	now = now.UTC()
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockOAuthClient(ctx, tx, clientID)
		if err != nil {
			return err
		}
		if current.Source == biz.ClientSourceStatic {
			return biz.ErrStaticClientImmutable
		}
		if current.Etag != expectedEtag {
			return biz.ErrMutationMiss
		}
		return cascadeRevokeClientTx(ctx, tx, clientID, true, now)
	})
}

func (repo *oauthClientRepository) CreateSecret(
	ctx context.Context,
	clientID string,
	secret *identityv1.OAuthClientSecret,
	secretHash string,
	now time.Time,
) (*identityv1.OAuthClientSecret, error) {
	now = now.UTC()
	var created *identityv1.OAuthClientSecret
	err := inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockOAuthClient(ctx, tx, clientID)
		if err != nil {
			return err
		}
		if current.Source == biz.ClientSourceStatic {
			return biz.ErrStaticClientImmutable
		}
		if current.TokenEndpointAuthMethod == biz.AuthMethodNone {
			return fmt.Errorf("%w: public client cannot hold secrets", biz.ErrInvalidClientConfig)
		}
		count, err := tx.OAuthClientSecret.Query().Where(oauthclientsecret.ClientIDEQ(clientID)).Count(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if count >= biz.MaxClientSecrets {
			return biz.ErrSecretLimitExceeded
		}
		builder := tx.OAuthClientSecret.Create().
			SetID(secret.GetSecretId()).
			SetClientID(clientID).
			SetName(secret.GetName()).
			SetSecretPrefix(secret.GetSecretPrefix()).
			SetSecretHash(secretHash).
			SetCreateTime(now)
		if secret.GetExpiresTime() != nil {
			builder.SetExpiresTime(secret.GetExpiresTime().AsTime().UTC())
		}
		saved, err := builder.Save(ctx)
		if err != nil {
			return translateEntError(err)
		}
		created = projectSecretMetadata(saved)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (repo *oauthClientRepository) DeleteSecret(
	ctx context.Context,
	clientID, secretID string,
	now time.Time,
) error {
	now = now.UTC()
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockOAuthClient(ctx, tx, clientID)
		if err != nil {
			return err
		}
		if current.Source == biz.ClientSourceStatic {
			return biz.ErrStaticClientImmutable
		}
		if current.TokenEndpointAuthMethod == biz.AuthMethodNone {
			return fmt.Errorf("%w: public client has no secrets", biz.ErrInvalidClientConfig)
		}
		secrets, err := tx.OAuthClientSecret.Query().
			Where(oauthclientsecret.ClientIDEQ(clientID)).
			All(ctx)
		if err != nil {
			return translateEntError(err)
		}
		var (
			foundTarget     bool
			targetActive    bool
			remainingActive int
		)
		for _, item := range secrets {
			active := item.ExpiresTime == nil || item.ExpiresTime.After(now)
			if item.ID == secretID {
				foundTarget = true
				targetActive = active
				continue
			}
			if active {
				remainingActive++
			}
		}
		if !foundTarget {
			return biz.ErrNotFound
		}
		if current.ActorType != string(security.ActorTypeServiceAccount) && ((targetActive && remainingActive < 1) || len(secrets) <= 1) {
			return biz.ErrLastActiveSecret
		}
		return translateEntError(tx.OAuthClientSecret.DeleteOneID(secretID).Exec(ctx))
	})
}

func lockOAuthClient(ctx context.Context, tx *entmodel.Tx, clientID string) (*entmodel.OAuthClient, error) {
	entity, err := tx.OAuthClient.Query().Where(oauthclient.IDEQ(clientID)).ForUpdate().Only(ctx)
	return entity, translateEntError(err)
}

func cascadeRevokeClientTx(ctx context.Context, tx *entmodel.Tx, clientID string, deleteClient bool, now time.Time) error {
	pendingReqIDs, err := tx.OIDCAuthorizationRequest.Query().
		Where(
			oidcauthorizationrequest.ClientIDEQ(clientID),
			oidcauthorizationrequest.DoneEQ(false),
		).
		IDs(ctx)
	if err != nil {
		return translateEntError(err)
	}
	if len(pendingReqIDs) > 0 {
		if _, err := tx.AuthFlow.Update().
			Where(
				authflow.OidcRequestIDIn(pendingReqIDs...),
				authflow.StatusEQ(authflow.StatusActive),
			).
			SetStatus(authflow.StatusInvalidated).
			SetUpdateTime(now).
			Save(ctx); err != nil {
			return translateEntError(err)
		}
		if _, err := tx.OIDCAuthorizationRequest.Delete().
			Where(oidcauthorizationrequest.IDIn(pendingReqIDs...)).
			Exec(ctx); err != nil {
			return translateEntError(err)
		}
	}

	if _, err := tx.OAuthAuthorizationCode.Update().
		Where(
			oauthauthorizationcode.ClientIDEQ(clientID),
			oauthauthorizationcode.ConsumedTimeIsNil(),
		).
		SetConsumedTime(now).
		Save(ctx); err != nil {
		return translateEntError(err)
	}

	if err := revokeOAuthSessions(ctx, tx, now, oauthtokensession.ClientIDEQ(clientID)); err != nil {
		return err
	}

	if _, err := tx.OAuthAccessToken.Update().
		Where(
			oauthaccesstoken.ClientIDEQ(clientID),
			oauthaccesstoken.RevokedTimeIsNil(),
		).
		SetRevokedTime(now).
		Save(ctx); err != nil {
		return translateEntError(err)
	}

	if deleteClient {
		if _, err := tx.OAuthClientSecret.Delete().Where(oauthclientsecret.ClientIDEQ(clientID)).Exec(ctx); err != nil {
			return translateEntError(err)
		}
		if _, err := tx.OAuthConsent.Delete().Where(oauthconsent.ClientIDEQ(clientID)).Exec(ctx); err != nil {
			return translateEntError(err)
		}
		if err := tx.OAuthClient.DeleteOneID(clientID).Exec(ctx); err != nil {
			return translateEntError(err)
		}
	}
	return nil
}

func (repo *oauthClientRepository) projectOAuthClient(
	ctx context.Context,
	client *entmodel.Client,
	entity *entmodel.OAuthClient,
) (*identityv1.OAuthClient, error) {
	resources, err := projectOAuthClientsWithClient(ctx, client, repo.mapper, []*entmodel.OAuthClient{entity})
	if err != nil {
		return nil, err
	}
	return resources[0], nil
}

func projectOAuthClientsWithClient(
	ctx context.Context,
	client *entmodel.Client,
	mapper *crudmapper.ResourceMapper[*identityv1.OAuthClient, entmodel.OAuthClient],
	entities []*entmodel.OAuthClient,
) ([]*identityv1.OAuthClient, error) {
	if len(entities) == 0 {
		return nil, nil
	}
	clientIDs := make([]string, len(entities))
	for index, entity := range entities {
		clientIDs[index] = entity.ID
	}
	secretRows, err := client.OAuthClientSecret.Query().
		Where(oauthclientsecret.ClientIDIn(clientIDs...)).
		Order(oauthclientsecret.ByCreateTime(entsql.OrderAsc()), oauthclientsecret.ByID(entsql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	secretsByClientID := make(map[string][]*identityv1.OAuthClientSecret, len(entities))
	for _, sec := range secretRows {
		secretsByClientID[sec.ClientID] = append(secretsByClientID[sec.ClientID], projectSecretMetadata(sec))
	}
	resources := make([]*identityv1.OAuthClient, len(entities))
	for index, entity := range entities {
		resource, err := mapper.TryToDTO(entity)
		if err != nil {
			return nil, fmt.Errorf("map OAuthClient %q: %w", entity.ID, err)
		}
		resource.Secrets = secretsByClientID[entity.ID]
		resources[index] = resource
	}
	return resources, nil
}

func projectSecretMetadata(entity *entmodel.OAuthClientSecret) *identityv1.OAuthClientSecret {
	out := &identityv1.OAuthClientSecret{
		SecretId:     entity.ID,
		Name:         entity.Name,
		SecretPrefix: entity.SecretPrefix,
		CreateTime:   timestamppb.New(entity.CreateTime.UTC()),
	}
	if entity.ExpiresTime != nil {
		out.ExpiresTime = timestamppb.New(entity.ExpiresTime.UTC())
	}
	if entity.LastUsedTime != nil {
		out.LastUsedTime = timestamppb.New(entity.LastUsedTime.UTC())
	}
	return out
}
