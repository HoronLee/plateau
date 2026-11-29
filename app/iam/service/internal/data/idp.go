package data

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/authflow"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/federatedidentity"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/identityprovider"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

var listIdentityProvidersScope = []byte("iam.identity_providers.v1:all")

type identityProviderRepository struct {
	ent            *entmodel.Client
	externalOrigin string
	listFields     *entcrud.ListFields[*entmodel.IdentityProvider]
	mapper         *crudmapper.ResourceMapper[*iamidpv1.IdentityProvider, entmodel.IdentityProvider]
	clear          *entcrud.ClearHelper[*entmodel.IdentityProviderMutation]
}

// NewIdentityProviderRepository constructs the Ent-backed IdentityProviderRepo adapter.
func NewIdentityProviderRepository(data *Data, app *corepb.App) (biz.IdentityProviderRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("identity provider repository: data is nil")
	}
	externalOrigin := strings.TrimRight(strings.TrimSpace(app.GetExternalUrl()), "/")
	if externalOrigin == "" {
		return nil, fmt.Errorf("identity provider repository: external_url is empty")
	}
	listFields, err := entcrud.NewListFields[*entmodel.IdentityProvider](
		entcrud.Columns(identityprovider.ValidColumn),
		entcrud.Bind(iamidpv1.IdentityProviderFields.IdpId, identityprovider.FieldID).Filter(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.Template, identityprovider.FieldTemplate).Filter().Order().
			WithQueryConverter(enumQueryConverter("template", biz.IdpTemplateToStorage)).
			WithCursorConverter(enumCursorConverter("template", biz.IdpTemplateFromStorage)),
		entcrud.Bind(iamidpv1.IdentityProviderFields.Status, identityprovider.FieldStatus).Filter().Order().
			WithQueryConverter(enumQueryConverter("status", biz.IdpStatusToStorage)).
			WithCursorConverter(enumCursorConverter("status", biz.IdpStatusFromStorage)),
		entcrud.Bind(iamidpv1.IdentityProviderFields.DisplayName, identityprovider.FieldDisplayName).Filter().Order(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.Description, identityprovider.FieldDescription).Filter().Order().Nullable(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.LogoUri, identityprovider.FieldLogoURI).Filter().Order().Nullable(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.Issuer, identityprovider.FieldIssuer).Filter().Order().Nullable(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.ClientId, identityprovider.FieldClientID).Filter().Order(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.AllowAutoSignup, identityprovider.FieldAllowAutoSignup).Filter().Order(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.EmailLinkingPolicy, identityprovider.FieldEmailLinkingPolicy).Filter().Order().
			WithQueryConverter(enumQueryConverter("email_linking_policy", biz.EmailLinkingPolicyToStorage)).
			WithCursorConverter(enumCursorConverter("email_linking_policy", biz.EmailLinkingPolicyFromStorage)),
		entcrud.Bind(iamidpv1.IdentityProviderFields.CreateTime, identityprovider.FieldCreateTime).Filter().Order(),
		entcrud.Bind(iamidpv1.IdentityProviderFields.UpdateTime, identityprovider.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(iamidpv1.IdentityProviderFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](identityprovider.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build IAM IdentityProvider list fields: %w", err)
	}
	resourceMapper, err := newIdentityProviderResourceMapper()
	if err != nil {
		return nil, err
	}
	clear, err := entcrud.NewClearHelper(
		entcrud.RenameClear[*entmodel.IdentityProviderMutation](iamidpv1.IdentityProviderFields.Description, identityprovider.FieldDescription),
		entcrud.RenameClear[*entmodel.IdentityProviderMutation](iamidpv1.IdentityProviderFields.LogoUri, identityprovider.FieldLogoURI),
	)
	if err != nil {
		return nil, fmt.Errorf("build IAM IdentityProvider Clear helper: %w", err)
	}
	return &identityProviderRepository{
		ent:            data.ent,
		externalOrigin: externalOrigin,
		listFields:     listFields,
		mapper:         resourceMapper,
		clear:          clear,
	}, nil
}

func newIdentityProviderResourceMapper() (*crudmapper.ResourceMapper[*iamidpv1.IdentityProvider, entmodel.IdentityProvider], error) {
	resourceMapper, err := crudmapper.NewResourceMapper[*iamidpv1.IdentityProvider, entmodel.IdentityProvider](
		crudmapper.WithConverters(
			enumPtrConverter("template", biz.IdpTemplateFromStorage),
			enumValueConverter("status", biz.IdpStatusFromStorage),
			enumPtrConverter("email_linking_policy", biz.EmailLinkingPolicyFromStorage),
			boolPtrConverter("allow_auto_signup"),
		),
		crudmapper.WithFieldMapping("ID", iamidpv1.IdentityProviderFields.IdpId),
		crudmapper.WithFieldMapping("LogoURI", iamidpv1.IdentityProviderFields.LogoUri),
		crudmapper.WithFieldMapping("ClientID", iamidpv1.IdentityProviderFields.ClientId),
		crudmapper.WithResourceName(func(value *entmodel.IdentityProvider) (string, error) {
			return iamidpv1.NewIdentityProviderName(value.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build IAM IdentityProvider resource mapper: %w", err)
	}
	return resourceMapper, nil
}

func (repo *identityProviderRepository) Create(
	ctx context.Context,
	resource *iamidpv1.IdentityProvider,
	secretCiphertext []byte,
	secretPrefix string,
	now time.Time,
) (*iamidpv1.IdentityProvider, error) {
	now = now.UTC()
	templateStorage, err := biz.IdpTemplateToStorage(resource.GetTemplate())
	if err != nil {
		return nil, err
	}
	policyStorage, err := biz.EmailLinkingPolicyToStorage(resource.GetEmailLinkingPolicy())
	if err != nil {
		return nil, err
	}
	etag, err := biz.NewID()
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

func (repo *identityProviderRepository) Get(ctx context.Context, idpID string) (*iamidpv1.IdentityProvider, error) {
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
) (corecrud.ListResult[*iamidpv1.IdentityProvider], error) {
	result, err := entcrud.List(ctx, repo.ent.IdentityProvider.Query(), query, repo.listFields, listIdentityProvidersScope)
	if err != nil {
		return corecrud.ListResult[*iamidpv1.IdentityProvider]{}, translateEntError(err)
	}
	resources, err := repo.projectIdentityProvidersWithClient(ctx, repo.ent, result.Items())
	if err != nil {
		return corecrud.ListResult[*iamidpv1.IdentityProvider]{}, err
	}
	var total *int64
	if value, ok := result.TotalSize(); ok {
		total = &value
	}
	return corecrud.NewListResult(query, resources, result.NextPageToken(), total)
}

func (repo *identityProviderRepository) ListPublicActive(ctx context.Context) ([]*authnpb.ExternalIdentityProvider, error) {
	entities, err := repo.ent.IdentityProvider.Query().
		Where(identityprovider.StatusEQ(biz.IdpStatusActive)).
		Order(identityprovider.ByCreateTime(entsql.OrderAsc()), identityprovider.ByID(entsql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	out := make([]*authnpb.ExternalIdentityProvider, 0, len(entities))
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
	resource *iamidpv1.IdentityProvider,
	mask *fieldmaskpb.FieldMask,
	secretCiphertext []byte,
	secretPrefix, expectedEtag string,
	now time.Time,
) (*iamidpv1.IdentityProvider, error) {
	now = now.UTC()
	etag, err := biz.NewID()
	if err != nil {
		return nil, err
	}
	var projected *iamidpv1.IdentityProvider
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
			return fmt.Errorf("apply IAM IdentityProvider Clear intents: %w", err)
		}

		for _, path := range mask.GetPaths() {
			switch path {
			case iamidpv1.IdentityProviderFields.DisplayName.String():
				if resource.DisplayName != nil {
					builder.SetDisplayName(resource.GetDisplayName())
				}
			case iamidpv1.IdentityProviderFields.Description.String():
				if resource.Description != nil {
					builder.SetDescription(resource.GetDescription())
				}
			case iamidpv1.IdentityProviderFields.LogoUri.String():
				if resource.LogoUri != nil {
					builder.SetLogoURI(resource.GetLogoUri())
				}
			case iamidpv1.IdentityProviderFields.Issuer.String():
				if resource.Issuer != nil {
					builder.SetIssuer(resource.GetIssuer())
				} else {
					builder.ClearIssuer()
				}
			case iamidpv1.IdentityProviderFields.ClientId.String():
				if resource.ClientId != nil {
					builder.SetClientID(resource.GetClientId())
				}
			case iamidpv1.IdentityProviderFields.Scopes.String():
				builder.SetScopes(slices.Concat([]string{}, resource.GetScopes()))
			case iamidpv1.IdentityProviderFields.AllowAutoSignup.String():
				if resource.AllowAutoSignup != nil {
					builder.SetAllowAutoSignup(resource.GetAllowAutoSignup())
				}
			case iamidpv1.IdentityProviderFields.EmailLinkingPolicy.String():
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
	status iamidpv1.IdentityProviderStatus,
	now time.Time,
) (*iamidpv1.IdentityProvider, error) {
	targetStatus, err := biz.IdpStatusToStorage(status)
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	etag, err := biz.NewID()
	if err != nil {
		return nil, err
	}
	var projected *iamidpv1.IdentityProvider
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
) (*iamidpv1.IdentityProvider, error) {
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
) ([]*iamidpv1.IdentityProvider, error) {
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

	resources := make([]*iamidpv1.IdentityProvider, len(entities))
	for i, entity := range entities {
		resource, err := repo.mapper.TryToDTO(entity)
		if err != nil {
			return nil, fmt.Errorf("map IAM IdentityProvider %q: %w", entity.ID, err)
		}
		resource.ClientSecret = nil
		resource.HasClientSecret = len(entity.ClientSecretCiphertext) > 0
		resource.CallbackUrl = biz.BuildIdpCallbackURL(repo.externalOrigin, entity.ID)
		resource.LinkedUserCount = countsByIdpID[entity.ID]
		resources[i] = resource
	}
	return resources, nil
}

func toPublicIdentityProvider(entity *entmodel.IdentityProvider) (*authnpb.ExternalIdentityProvider, error) {
	template, err := biz.IdpTemplateFromStorage(entity.Template)
	if err != nil {
		return nil, err
	}
	return &authnpb.ExternalIdentityProvider{
		IdpId:           entity.ID,
		DisplayName:     entity.DisplayName,
		Template:        template,
		LogoUri:         derefString(entity.LogoURI),
		AllowAutoSignup: entity.AllowAutoSignup,
	}, nil
}
