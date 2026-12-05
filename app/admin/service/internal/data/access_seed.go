package data

import (
	"context"
	"fmt"

	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	fgaclient "github.com/openfga/go-sdk/client"
)

type adminSeedRepo struct {
	fga *fgaclient.OpenFgaClient
}

// NewAdminSeedRepo constructs biz.AdminSeedRepo using the official OpenFGA SDK client.
func NewAdminSeedRepo(data *Data) (biz.AdminSeedRepo, error) {
	if data == nil || data.fga == nil {
		return nil, fmt.Errorf("admin seed repo: OpenFGA client is nil")
	}
	return &adminSeedRepo{fga: data.fga}, nil
}

func (r *adminSeedRepo) HasSuperAdmin(ctx context.Context) (bool, error) {
	relation := biz.RelationSuperAdmin
	object := biz.PlatformResourceType + ":" + biz.PlatformResourceID
	pageSize := int32(1)

	resp, err := r.fga.Read(ctx).
		Body(fgaclient.ClientReadRequest{
			Relation: &relation,
			Object:   &object,
		}).
		Options(fgaclient.ClientReadOptions{
			PageSize: &pageSize,
		}).
		Execute()
	if err != nil {
		return false, fmt.Errorf("read OpenFGA super_admin tuples: %w", err)
	}
	return len(resp.GetTuples()) > 0, nil
}

func (r *adminSeedRepo) EnsureAdminTuple(ctx context.Context, userID string) error {
	_, err := r.fga.Write(ctx).
		Body(fgaclient.ClientWriteRequest{
			Writes: []fgaclient.ClientTupleKey{
				{
					User:     "user:" + userID,
					Relation: biz.RelationSuperAdmin,
					Object:   biz.PlatformResourceType + ":" + biz.PlatformResourceID,
				},
			},
		}).
		Options(fgaclient.ClientWriteOptions{
			Conflict: fgaclient.ClientWriteConflictOptions{
				OnDuplicateWrites: fgaclient.CLIENT_WRITE_REQUEST_ON_DUPLICATE_WRITES_IGNORE,
			},
		}).
		Execute()
	if err != nil {
		return fmt.Errorf("write OpenFGA super_admin tuple: %w", err)
	}
	return nil
}
