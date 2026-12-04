package server

import (
	"log/slog"

	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer constructs the internal operations HTTP server (/healthz, /readyz, /metrics) on port 20010.
func NewHTTPServer(c *corepb.Server, obs *corepb.Observability, m *metrics.Metrics, l *slog.Logger) (*khttp.Server, error) {
	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithObservability(obs, m, l.With("scope", "audit/server/http")),
		svrhttp.WithHealthCheck(health.NewHandler()),
	)
}
