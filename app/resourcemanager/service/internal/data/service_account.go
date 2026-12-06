package data

import (
	"context"
	"fmt"
	"time"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent/projectmember"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent/serviceaccount"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
	"github.com/Servora-Kit/plateau/security"
)

type serviceAccountRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.ServiceAccount]
	mapper     *crudmapper.ResourceMapper[*resourcemanagerv1.ServiceAccount, entmodel.ServiceAccount]
	clear      *entcrud.ClearHelper
}

// NewServiceAccountRepo constructs biz.ServiceAccountRepo backed by Ent, ListFields, ResourceMapper, and ClearHelper.
func NewServiceAccountRepo(data *Data) (biz.ServiceAccountRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("resourcemanager service account repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.ServiceAccount](
		entcrud.Columns(serviceaccount.ValidColumn),
		entcrud.Bind(resourcemanagerv1.ServiceAccountFields.ServiceAccountId, serviceaccount.FieldID).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ServiceAccountFields.AccountId, serviceaccount.FieldAccountID).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ServiceAccountFields.Oauth2ClientId, serviceaccount.FieldOauth2ClientID).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ServiceAccountFields.DisplayName, serviceaccount.FieldDisplayName).Filter().Order().Nullable(),
		entcrud.WithEnum(
			entcrud.Bind(resourcemanagerv1.ServiceAccountFields.State, serviceaccount.FieldState).Filter().Order(),
			biz.ServiceAccountStateToStorage,
			biz.ServiceAccountStateFromStorage,
		),
		entcrud.Bind(resourcemanagerv1.ServiceAccountFields.CreateTime, serviceaccount.FieldCreateTime).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ServiceAccountFields.UpdateTime, serviceaccount.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(resourcemanagerv1.ServiceAccountFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](serviceaccount.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build ServiceAccount ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*resourcemanagerv1.ServiceAccount, entmodel.ServiceAccount](
		crudmapper.WithEnum(biz.ServiceAccountStateFromStorage),
		crudmapper.WithFieldMapping("ID", resourcemanagerv1.ServiceAccountFields.ServiceAccountId),
		crudmapper.WithFieldMapping("Oauth2ClientID", resourcemanagerv1.ServiceAccountFields.Oauth2ClientId),
		crudmapper.WithResourceName(func(po *entmodel.ServiceAccount) (string, error) {
			return resourcemanagerv1.NewServiceAccountName(po.ProjectID, po.ID).Format()
		}),
		crudmapper.WithPostToDTOHook(func(po *entmodel.ServiceAccount, dto *resourcemanagerv1.ServiceAccount) error {
			dto.Parent = resourcemanagerv1.NewProjectName(po.ProjectID).MustFormat()
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build ServiceAccount ResourceMapper: %w", err)
	}
	clearHelper, err := entcrud.NewClearHelper()
	if err != nil {
		return nil, fmt.Errorf("build ServiceAccount ClearHelper: %w", err)
	}
	return &serviceAccountRepo{
		ent:        data.ent,
		listFields: listFields,
		mapper:     mapper,
		clear:      clearHelper,
	}, nil
}

func (r *serviceAccountRepo) Create(
	ctx context.Context,
	orgID, projectID string,
	sa *resourcemanagerv1.ServiceAccount,
) (*resourcemanagerv1.ServiceAccount, error) {
	storedState, err := biz.ServiceAccountStateToStorage(sa.GetState())
	if err != nil {
		return nil, err
	}
	var saved *entmodel.ServiceAccount
	err = entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		taken, err := tx.ServiceAccount.Query().
			Where(serviceaccount.ProjectIDEQ(projectID), serviceaccount.AccountIDEQ(sa.GetAccountId())).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if taken {
			return biz.ErrAlreadyExists
		}
		builder := tx.ServiceAccount.Create().
			SetID(sa.GetServiceAccountId()).
			SetOrganizationID(orgID).
			SetProjectID(projectID).
			SetAccountID(sa.GetAccountId()).
			SetOauth2ClientID(sa.GetOauth2ClientId()).
			SetState(storedState).
			SetEtag(sa.GetEtag())
		if sa.DisplayName != nil {
			builder.SetDisplayName(sa.GetDisplayName())
		}
		if sa.Description != nil {
			builder.SetDescription(sa.GetDescription())
		}
		saved, err = builder.Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *serviceAccountRepo) Get(ctx context.Context, projectID, saID string) (*resourcemanagerv1.ServiceAccount, error) {
	po, err := r.ent.ServiceAccount.Query().
		Where(serviceaccount.ProjectIDEQ(projectID), serviceaccount.IDEQ(saID)).
		Only(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTO(po)
}

func (r *serviceAccountRepo) ListByIDs(ctx context.Context, saIDs []string) ([]*resourcemanagerv1.ServiceAccount, error) {
	if len(saIDs) == 0 {
		return nil, nil
	}
	pos, err := r.ent.ServiceAccount.Query().
		Where(serviceaccount.IDIn(saIDs...)).
		All(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTOs(pos)
}

func (r *serviceAccountRepo) ListByProject(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*resourcemanagerv1.ServiceAccount], error) {
	scope := []byte("resourcemanager.service_accounts.v1:" + projectID)
	q := r.ent.ServiceAccount.Query().Where(serviceaccount.ProjectIDEQ(projectID))
	result, err := entcrud.List(ctx, q, query, r.listFields, scope)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccount]{}, translateEntError(err)
	}
	items, err := r.mapper.TryToDTOs(result.Items())
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ServiceAccount]{}, err
	}
	return corecrud.MapListResult(result, items), nil
}

func (r *serviceAccountRepo) ListActiveByProject(ctx context.Context, projectID string) ([]*resourcemanagerv1.ServiceAccount, error) {
	pos, err := r.ent.ServiceAccount.Query().
		Where(
			serviceaccount.ProjectIDEQ(projectID),
			serviceaccount.StateEQ(biz.ServiceAccountStateActive),
		).
		Order(entmodel.Asc(serviceaccount.FieldID)).
		All(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTOs(pos)
}

func (r *serviceAccountRepo) Update(
	ctx context.Context,
	projectID, saID string,
	prepared corecrud.PreparedUpdate[*resourcemanagerv1.ServiceAccount],
	newEtag string,
) (*resourcemanagerv1.ServiceAccount, error) {
	res := prepared.Resource()
	var saved *entmodel.ServiceAccount
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.ServiceAccount.Query().
			Where(serviceaccount.ProjectIDEQ(projectID), serviceaccount.IDEQ(saID), entdriver.ForUpdate).
			Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if expected := prepared.Etag(); expected != "" && current.Etag != expected {
			return biz.ErrEtagMismatch
		}
		upd := tx.ServiceAccount.UpdateOneID(saID).
			SetEtag(newEtag).
			SetUpdateTime(time.Now())
		if err := r.clear.Apply(res, prepared.WriteMask(), upd.Mutation()); err != nil {
			return err
		}
		if prepared.Has(resourcemanagerv1.ServiceAccountUpdateFields.DisplayName) && res.DisplayName != nil {
			upd.SetDisplayName(res.GetDisplayName())
		}
		if prepared.Has(resourcemanagerv1.ServiceAccountUpdateFields.Description) && res.Description != nil {
			upd.SetDescription(res.GetDescription())
		}
		saved, err = upd.Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *serviceAccountRepo) SetState(
	ctx context.Context,
	projectID, saID string,
	state resourcemanagerv1.ServiceAccountState,
	expectedEtag, newEtag string,
) (*resourcemanagerv1.ServiceAccount, error) {
	storedState, err := biz.ServiceAccountStateToStorage(state)
	if err != nil {
		return nil, err
	}
	var saved *entmodel.ServiceAccount
	err = entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.ServiceAccount.Query().
			Where(serviceaccount.ProjectIDEQ(projectID), serviceaccount.IDEQ(saID), entdriver.ForUpdate).
			Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if expectedEtag != "" && current.Etag != expectedEtag {
			return biz.ErrEtagMismatch
		}
		saved, err = tx.ServiceAccount.UpdateOneID(saID).
			SetState(storedState).
			SetEtag(newEtag).
			SetUpdateTime(time.Now()).
			Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *serviceAccountRepo) HardDelete(ctx context.Context, saID string) error {
	return translateEntError(r.ent.ServiceAccount.DeleteOneID(saID).Exec(ctx))
}

func (r *serviceAccountRepo) HardDeleteWithBindings(
	ctx context.Context,
	projectID, saID, expectedEtag string,
) ([]string, error) {
	var boundProjectIDs []string
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.ServiceAccount.Query().
			Where(serviceaccount.ProjectIDEQ(projectID), serviceaccount.IDEQ(saID), entdriver.ForUpdate).
			Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if expectedEtag != "" && current.Etag != expectedEtag {
			return biz.ErrEtagMismatch
		}
		bindings, err := tx.ProjectMember.Query().
			Where(
				projectmember.OrganizationIDEQ(current.OrganizationID),
				projectmember.ActorTypeEQ(string(security.ActorTypeServiceAccount)),
				projectmember.ActorIDEQ(saID),
			).
			All(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if len(bindings) > 0 {
			boundProjectIDs = make([]string, len(bindings))
			for i, b := range bindings {
				boundProjectIDs[i] = b.ProjectID
			}
			if _, err := tx.ProjectMember.Delete().
				Where(
					projectmember.OrganizationIDEQ(current.OrganizationID),
					projectmember.ActorTypeEQ(string(security.ActorTypeServiceAccount)),
					projectmember.ActorIDEQ(saID),
				).
				Exec(ctx); err != nil {
				return translateEntError(err)
			}
		}
		return translateEntError(tx.ServiceAccount.DeleteOneID(saID).Exec(ctx))
	})
	if err != nil {
		return nil, err
	}
	return boundProjectIDs, nil
}
