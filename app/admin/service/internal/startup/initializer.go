// Package startup coordinates Admin startup initialization before traffic is served.
package startup

import (
	"context"
	"fmt"
	"time"

	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	"github.com/google/wire"
)

const startupSeedTimeout = 10 * time.Second

// ProviderSet provides Admin startup initialization hooks.
var ProviderSet = wire.NewSet(NewInitializer)

// Initializer reconciles bootstrap administrator privileges during Kratos BeforeStart.
type Initializer struct {
	seed *biz.SeedInitializer
}

// NewInitializer constructs Initializer for bootstrap administrator seed synchronization.
func NewInitializer(seed *biz.SeedInitializer) (*Initializer, error) {
	if seed == nil {
		return nil, fmt.Errorf("admin startup initializer: seed initializer is nil")
	}
	return &Initializer{seed: seed}, nil
}

// Initialize reconciles bootstrap_admin_email against Identity and OpenFGA before traffic is served.
// Downstream Identity or OpenFGA failures fail fast; when the configured user has not registered in Identity yet,
// SeedInitializer returns nil and retries on the first GetAccess check.
func (i *Initializer) Initialize(ctx context.Context) error {
	seedCtx, cancel := context.WithTimeout(ctx, startupSeedTimeout)
	defer cancel()

	if err := i.seed.Ensure(seedCtx); err != nil {
		return fmt.Errorf("admin startup seed: %w", err)
	}
	return nil
}
