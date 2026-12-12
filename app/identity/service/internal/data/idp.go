package data

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/authflow"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/federatedidentity"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/identityprovider"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	entcrud "github.com/Servora-Kit/servora/infra/entgo/crud"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

var listIdentityProvidersScope = []byte("identity.identity_providers.v1:all")

type identityProviderRepository struct {
	ent            *entmodel.Client
	externalOrigin string
	listFields     *entcrud.ListFields[*entmodel.IdentityProvider]
	mapper         *crudmapper.ResourceMapper[*identityv1.IdentityProvider, entmodel.IdentityProvider]
	clear          *entcrud.ClearHelper
}

// NewIdentityProviderRepository constructs the Ent-backed IdentityProviderRepo adapter.
func NewIdentityProviderRepository(data *Data, app *bootstrapv1.App) (biz.IdentityProviderRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("identity provider repository: data is nil")
	}
	externalOrigin := strings.TrimRight(strings.TrimSpace(app.GetExternalUrl()), "/")
	if externalOrigin == "" {
		return nil, fmt.Errorf("identity provider repository: external_url is empty")
	}
	listFields, err := entcrud.NewListFields[*entmodel.IdentityProvider](
		entcrud.Columns(identityprovider.ValidColumn),
		entcrud.Bind(identityv1.IdentityProviderFields.IdpId, identityprovider.FieldID).Filter(),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.IdentityProviderFields.Template, identityprovider.FieldTemplate).Filter().Order(),
			biz.IdpTemplateToStorage,
			biz.IdpTemplateFromStorage,
		),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.IdentityProviderFields.Status, identityprovider.FieldStatus).Filter().Order(),
			biz.IdpStatusToStorage,
			biz.IdpStatusFromStorage,
		),
		entcrud.Bind(identityv1.IdentityProviderFields.DisplayName, identityprovider.FieldDisplayName).Filter().Order(),
		entcrud.Bind(identityv1.IdentityProviderFields.Description, identityprovider.FieldDescription).Filter().Order().Nullable(),
		entcrud.Bind(identityv1.IdentityProviderFields.LogoUri, identityprovider.FieldLogoURI).Filter().Order().Nullable(),
		entcrud.Bind(identityv1.IdentityProviderFields.Issuer, identityprovider.FieldIssuer).Filter().Order().Nullable(),
		entcrud.Bind(identityv1.IdentityProviderFields.ClientId, identityprovider.FieldClientID).Filter().Order(),
		entcrud.Bind(identityv1.IdentityProviderFields.AllowAutoSignup, identityprovider.FieldAllowAutoSignup).Filter().Order(),
		entcrud.WithEnum(
			entcrud.Bind(identityv1.IdentityProviderFields.EmailLinkingPolicy, identityprovider.FieldEmailLinkingPolicy).Filter().Order(),
			biz.EmailLinkingPolicyToStorage,
			biz.EmailLinkingPolicyFromStorage,
		),
		entcrud.Bind(identityv1.IdentityProviderFields.CreateTime, identityprovider.FieldCreateTime).Filter().Order(),
		entcrud.Bind(identityv1.IdentityProviderFields.UpdateTime, identityprovider.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(identityv1.IdentityProviderFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](identityprovider.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build IdentityProvider list fields: %w", err)
	}
	resourceMapper, err := newIdentityProviderResourceMapper()
	if err != nil {
		return nil, err
	}
	clear, err := entcrud.NewClearHelper(
		entcrud.RenameClear(identityv1.IdentityProviderUpdateFields.Description, identityprovider.FieldDescription),
		entcrud.RenameClear(identityv1.IdentityProviderUpdateFields.LogoUri, identityprovider.FieldLogoURI),
	)
	if err != nil {
		return nil, fmt.Errorf("build IdentityProvider Clear helper: %w", err)
	}
	return &identityProviderRepository{
		ent:            data.ent,
		externalOrigin: externalOrigin,
		listFields:     listFields,
		mapper:         resourceMapper,
		clear:          clear,
	}, nil
}

func newIdentityProviderResourceMapper() (*crudmapper.ResourceMapper[*identityv1.IdentityProvider, entmodel.IdentityProvider], error) {
	resourceMapper, err := crudmapper.NewResourceMapper[*identityv1.IdentityProvider, entmodel.IdentityProvider](
		crudmapper.WithEnum(biz.IdpTemplateFromStorage),
		crudmapper.WithEnum(biz.IdpStatusFromStorage),
		crudmapper.WithEnum(biz.EmailLinkingPolicyFromStorage),
		crudmapper.WithFieldMapping("ID", identityv1.IdentityProviderFields.IdpId),
		crudmapper.WithFieldMapping("LogoURI", identityv1.IdentityProviderFields.LogoUri),
		crudmapper.WithFieldMapping("ClientID", identityv1.IdentityProviderFields.ClientId),
		crudmapper.WithResourceName(func(value *entmodel.IdentityProvider) (string, error) {
			return identityv1.NewIdentityProviderName(value.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build IdentityProvider resource mapper: %w", err)
	}
	return resourceMapper, nil
}

func (repo *identityProviderRepository) Create(
	ctx context.Context,
	resource *identityv1.IdentityProvider,
	secretCiphertext []byte,
	secretPrefix string,
	now time.Time,
) (*identityv1.IdentityProvider, error) {
	now = now.UTC()
	templateStorage, err := biz.IdpTemplateToStorage(resource.GetTemplate())
	if err != nil {
		return nil, err
	}
	policyStorage, err := biz.EmailLinkingPolicyToStorage(resource.GetEmailLinkingPolicy())
	if err != nil {
		return nil, err
	}
	etag, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	saved, err := repo.ent.IdentityProvider.Create().
		SetID(resource.GetIdpId()).
		SetTemplate(templateStorage).
		SetStatus(biz.IdpStatusActive).
		SetDisplayName(resource.GetDisplayName()).
		SetNillableDescription(resource.Description).
		SetNillableLogoURI(resource.LogoUri).
		SetNillableIssuer(resource.Issuer).
		SetClientID(resource.GetClientId()).
		SetClientSecretCiphertext(slices.Clone(secretCiphertext)).
		SetClientSecretPrefix(secretPrefix).
		SetScopes(slices.Concat([]string{}, resource.GetScopes())).
		SetAllowAutoSignup(resource.GetAllowAutoSignup()).
		SetEmailLinkingPolicy(policyStorage).
		SetEtag(etag).
		SetCreateTime(now).
		SetUpdateTime(now).
		Save(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return repo.projectIdentityProvider(ctx, repo.ent, saved)
}

func (repo *identityProviderRepository) Get(ctx context.Context, idpID string) (*identityv1.IdentityProvider, error) {
	entity, err := repo.ent.IdentityProvider.Get(ctx, idpID)
	if err != nil {
		return nil, translateEntError(err)
	}
	return repo.projectIdentityProvider(ctx, repo.ent, entity)
}

func (repo *identityProviderRepository) GetWithCiphertext(
	ctx context.Context,
	idpID string,
) (*biz.IdentityProviderSecretRecord, error) {
	entity, err := repo.ent.IdentityProvider.Get(ctx, idpID)
	if err != nil {
		return nil, translateEntError(err)
	}
	projected, err := repo.projectIdentityProvider(ctx, repo.ent, entity)
	if err != nil {
		return nil, err
	}
	return &biz.IdentityProviderSecretRecord{
		Provider:               projected,
		ClientSecretCiphertext: slices.Clone(entity.ClientSecretCiphertext),
	}, nil
}

func (repo *identityProviderRepository) List(
	ctx context.Context,
	query corecrud.ListQuery,
) (corecrud.ListResult[*identityv1.IdentityProvider], error) {
	result, err := entcrud.List(ctx, repo.ent.IdentityProvider.Query(), query, repo.listFields, listIdentityProvidersScope)
	if err != nil {
		return corecrud.ListResult[*identityv1.IdentityProvider]{}, translateEntError(err)
	}
	resources, err := repo.projectIdentityProvidersWithClient(ctx, repo.ent, result.Items())
	if err != nil {
		return corecrud.ListResult[*identityv1.IdentityProvider]{}, err
	}
	return corecrud.MapListResult(result, resources), nil
}

func (repo *identityProviderRepository) ListPublicActive(ctx context.Context) ([]*identityv1.ExternalIdentityProvider, error) {
	entities, err := repo.ent.IdentityProvider.Query().
		Where(identityprovider.StatusEQ(biz.IdpStatusActive)).
		Order(identityprovider.ByCreateTime(entsql.OrderAsc()), identityprovider.ByID(entsql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	out := make([]*identityv1.ExternalIdentityProvider, 0, len(entities))
	for _, entity := range entities {
		pub, convErr := toPublicIdentityProvider(entity)
		if convErr != nil {
			return nil, convErr
		}
		out = append(out, pub)
	}
	return out, nil
}

func (repo *identityProviderRepository) Update(
	ctx context.Context,
	idpID string,
	resource *identityv1.IdentityProvider,
	mask *fieldmaskpb.FieldMask,
	secretCiphertext []byte,
	secretPrefix, expectedEtag string,
	now time.Time,
) (*identityv1.IdentityProvider, error) {
	now = now.UTC()
	etag, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	var projected *identityv1.IdentityProvider
	err = inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockIdentityProvider(ctx, tx, idpID)
		if err != nil {
			return err
		}
		if current.Etag != expectedEtag {
			return biz.ErrMutationMiss
		}

		builder := tx.IdentityProvider.UpdateOneID(idpID).Where(identityprovider.EtagEQ(expectedEtag))
		if err := repo.clear.Apply(resource, mask, builder.Mutation()); err != nil {
			return fmt.Errorf("apply IdentityProvider Clear intents: %w", err)
		}

		for _, path := range mask.GetPaths() {
			switch path {
			case identityv1.IdentityProviderFields.DisplayName.String():
				if resource.DisplayName != nil {
					builder.SetDisplayName(resource.GetDisplayName())
				}
			case identityv1.IdentityProviderFields.Description.String():
				if resource.Description != nil {
					builder.SetDescription(resource.GetDescription())
				}
			case identityv1.IdentityProviderFields.LogoUri.String():
				if resource.LogoUri != nil {
					builder.SetLogoURI(resource.GetLogoUri())
				}
			case identityv1.IdentityProviderFields.Issuer.String():
				if resource.Issuer != nil {
					builder.SetIssuer(resource.GetIssuer())
				} else {
					builder.ClearIssuer()
				}
			case identityv1.IdentityProviderFields.ClientId.String():
				if resource.ClientId != nil {
					builder.SetClientID(resource.GetClientId())
				}
			case identityv1.IdentityProviderFields.Scopes.String():
				builder.SetScopes(slices.Concat([]string{}, resource.GetScopes()))
			case identityv1.IdentityProviderFields.AllowAutoSignup.String():
				if resource.AllowAutoSignup != nil {
					builder.SetAllowAutoSignup(resource.GetAllowAutoSignup())
				}
			case identityv1.IdentityProviderFields.EmailLinkingPolicy.String():
				if resource.EmailLinkingPolicy != nil {
					policyStorage, convErr := biz.EmailLinkingPolicyToStorage(resource.GetEmailLinkingPolicy())
					if convErr != nil {
						return convErr
					}
					builder.SetEmailLinkingPolicy(policyStorage)
				}
			}
		}

		if len(secretCiphertext) > 0 {
			builder.SetClientSecretCiphertext(slices.Clone(secretCiphertext)).
				SetClientSecretPrefix(secretPrefix)
		}

		updated, err := builder.SetEtag(etag).SetUpdateTime(now).Save(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return biz.ErrMutationMiss
			}
			return translateEntError(err)
		}
		var projErr error
		projected, projErr = repo.projectIdentityProvider(ctx, tx.Client(), updated)
		return projErr
	})
	if err != nil {
		return nil, err
	}
	return projected, nil
}

func (repo *identityProviderRepository) UpdateStatus(
	ctx context.Context,
	idpID, expectedEtag string,
	status identityv1.IdentityProviderStatus,
	now time.Time,
) (*identityv1.IdentityProvider, error) {
	targetStatus, err := biz.IdpStatusToStorage(status)
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	etag, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	var projected *identityv1.IdentityProvider
	err = inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockIdentityProvider(ctx, tx, idpID)
		if err != nil {
			return err
		}
		if targetStatus == biz.IdpStatusActive && current.Status != biz.IdpStatusDisabled {
			return biz.ErrIdpInvalidState
		}
		if current.Etag != expectedEtag {
			return biz.ErrMutationMiss
		}
		updated, err := tx.IdentityProvider.UpdateOneID(idpID).
			Where(identityprovider.EtagEQ(expectedEtag)).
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
		if targetStatus == biz.IdpStatusDisabled {
			if err := invalidatePendingIdpAuthFlowsTx(ctx, tx, idpID, now); err != nil {
				return err
			}
		}
		var projErr error
		projected, projErr = repo.projectIdentityProvider(ctx, tx.Client(), updated)
		return projErr
	})
	if err != nil {
		return nil, err
	}
	return projected, nil
}

func (repo *identityProviderRepository) Delete(ctx context.Context, idpID, expectedEtag string, now time.Time) error {
	now = now.UTC()
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockIdentityProvider(ctx, tx, idpID)
		if err != nil {
			return err
		}
		if current.Etag != expectedEtag {
			return biz.ErrMutationMiss
		}
		if err := invalidatePendingIdpAuthFlowsTx(ctx, tx, idpID, now); err != nil {
			return err
		}
		if _, err := tx.FederatedIdentity.Delete().Where(federatedidentity.IdpIDEQ(idpID)).Exec(ctx); err != nil {
			return translateEntError(err)
		}
		return translateEntError(tx.IdentityProvider.DeleteOneID(idpID).Exec(ctx))
	})
}

func lockIdentityProvider(ctx context.Context, tx *entmodel.Tx, idpID string) (*entmodel.IdentityProvider, error) {
	entity, err := tx.IdentityProvider.Query().Where(identityprovider.IDEQ(idpID)).ForUpdate().Only(ctx)
	return entity, translateEntError(err)
}

func invalidatePendingIdpAuthFlowsTx(ctx context.Context, tx *entmodel.Tx, idpID string, now time.Time) error {
	_, err := tx.AuthFlow.Update().
		Where(
			authflow.PendingIdpIDEQ(idpID),
			authflow.StatusEQ(authflow.StatusActive),
		).
		SetStatus(authflow.StatusInvalidated).
		SetUpdateTime(now).
		Save(ctx)
	return translateEntError(err)
}

func (repo *identityProviderRepository) projectIdentityProvider(
	ctx context.Context,
	client *entmodel.Client,
	entity *entmodel.IdentityProvider,
) (*identityv1.IdentityProvider, error) {
	resources, err := repo.projectIdentityProvidersWithClient(ctx, client, []*entmodel.IdentityProvider{entity})
	if err != nil {
		return nil, err
	}
	return resources[0], nil
}

func (repo *identityProviderRepository) projectIdentityProvidersWithClient(
	ctx context.Context,
	client *entmodel.Client,
	entities []*entmodel.IdentityProvider,
) ([]*identityv1.IdentityProvider, error) {
	if len(entities) == 0 {
		return nil, nil
	}
	idpIDs := make([]string, len(entities))
	for i, entity := range entities {
		idpIDs[i] = entity.ID
	}
	var countRows []struct {
		IdpID string `json:"idp_id"`
		Count int64  `json:"count"`
	}
	if err := client.FederatedIdentity.Query().
		Where(federatedidentity.IdpIDIn(idpIDs...)).
		GroupBy(federatedidentity.FieldIdpID).
		Aggregate(entmodel.Count()).
		Scan(ctx, &countRows); err != nil {
		return nil, translateEntError(err)
	}
	countsByIdpID := make(map[string]int64, len(countRows))
	for _, row := range countRows {
		countsByIdpID[row.IdpID] = row.Count
	}

	resources := make([]*identityv1.IdentityProvider, len(entities))
	for i, entity := range entities {
		resource, err := repo.mapper.TryToDTO(entity)
		if err != nil {
			return nil, fmt.Errorf("map IdentityProvider %q: %w", entity.ID, err)
		}
		resource.ClientSecret = nil
		resource.HasClientSecret = len(entity.ClientSecretCiphertext) > 0
		resource.CallbackUrl = biz.BuildIdpCallbackURL(repo.externalOrigin, entity.ID)
		resource.LinkedUserCount = countsByIdpID[entity.ID]
		resources[i] = resource
	}
	return resources, nil
}

func toPublicIdentityProvider(entity *entmodel.IdentityProvider) (*identityv1.ExternalIdentityProvider, error) {
	template, err := biz.IdpTemplateFromStorage(entity.Template)
	if err != nil {
		return nil, err
	}
	return &identityv1.ExternalIdentityProvider{
		IdpId:           entity.ID,
		DisplayName:     entity.DisplayName,
		Template:        template,
		LogoUri:         derefString(entity.LogoURI),
		AllowAutoSignup: entity.AllowAutoSignup,
	}, nil
}
