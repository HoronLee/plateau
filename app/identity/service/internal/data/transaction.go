package data

import (
	"context"
	"database/sql"

	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
)

// inTx executes repository work atomically under Read Committed isolation and rolls back on errors or panic.
func inTx(ctx context.Context, client *entmodel.Client, fn func(*entmodel.Tx) error) error {
	return entdriver.InTx(ctx, func(ctx context.Context) (*entmodel.Tx, error) {
		return client.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}, fn)
}
