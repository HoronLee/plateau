// Package data manages ClickHouse persistence, schema initialization, and OpenFGA client resources for audit.service.
package data

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	auditconf "github.com/HoronLee/plateau/app/audit/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/audit/service/internal/data/schema"
	pkgch "github.com/Servora-Kit/servora/infra/clickhouse"
	fgapkg "github.com/Servora-Kit/servora/infra/openfga"
	"github.com/google/wire"
)

// ProviderSet provides audit data-layer dependencies.
var ProviderSet = wire.NewSet(
	pkgch.New,
	NewData,
	NewEventRepo,
	fgapkg.New,
)

// Data holds shared persistence resources owned by audit.service.
type Data struct {
	clickhouse driver.Conn
	log        *slog.Logger
}

// NewData ensures the ClickHouse events table and reconciles configured TTL before serving traffic.
func NewData(conn driver.Conn, auditCfg *auditconf.Audit, l *slog.Logger) (*Data, error) {
	if conn == nil {
		return nil, fmt.Errorf("audit data: ClickHouse connection is nil")
	}
	if l == nil {
		l = slog.Default()
	}
	log := l.With("scope", "audit/data")

	retentionDays := schema.DefaultRetentionDays
	if auditCfg.GetRetentionDays() > 0 {
		retentionDays = auditCfg.GetRetentionDays()
	}

	if err := schema.EnsureEventsTable(context.Background(), conn, retentionDays); err != nil {
		return nil, err
	}
	log.Info("audit events table ensured", "retention_days", retentionDays)

	return &Data{
		clickhouse: conn,
		log:        log,
	}, nil
}

// ClickHouse returns the validated ClickHouse connection.
func (d *Data) ClickHouse() driver.Conn {
	return d.clickhouse
}
