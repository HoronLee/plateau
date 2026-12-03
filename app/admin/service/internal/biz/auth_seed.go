package biz

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security"
	"golang.org/x/sync/singleflight"
)

// AdminSeedRepo checks existing platform super_admin tuples and writes the initial administrator tuple idempotently.
type AdminSeedRepo interface {
	HasSuperAdmin(ctx context.Context) (bool, error)
	EnsureAdminTuple(ctx context.Context, userID string) error
}

// SeedInitializer bootstraps an initial super_admin on platform:default when none exists in OpenFGA.
type SeedInitializer struct {
	displayEmail   string
	canonicalEmail string
	users          IdentityUserRepo
	seedRepo       AdminSeedRepo
	log            *slog.Logger

	seeded atomic.Bool
	sf     singleflight.Group
}

// NewSeedInitializer validates Admin bootstrap configuration and constructs SeedInitializer.
func NewSeedInitializer(cfg *adminconf.Admin, users IdentityUserRepo, seedRepo AdminSeedRepo, l *slog.Logger) (*SeedInitializer, error) {
	if users == nil || seedRepo == nil {
		return nil, fmt.Errorf("admin seed initializer: repository dependency is nil")
	}
	display := strings.TrimSpace(cfg.GetBootstrapAdminEmail())
	canonical := security.NormalizeEmail(display)
	if canonical == "" {
		return nil, fmt.Errorf("admin seed initializer: bootstrap_admin_email is empty")
	}
	if l == nil {
		l = slog.Default()
	}
	return &SeedInitializer{
		displayEmail:   display,
		canonicalEmail: canonical,
		users:          users,
		seedRepo:       seedRepo,
		log:            l.With("scope", "admin/biz/seed"),
	}, nil
}

// Seeded reports whether bootstrap administrator initialization has completed (either skipped because a
// super_admin already existed or seeded from bootstrap_admin_email) in this process.
func (s *SeedInitializer) Seeded() bool {
	return s.seeded.Load()
}

// Ensure verifies Identity and OpenFGA reachability and, only when platform:default has no existing
// super_admin in OpenFGA, grants user:<id> super_admin platform:default to bootstrap_admin_email.
func (s *SeedInitializer) Ensure(ctx context.Context) error {
	if s.seeded.Load() {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	ch := s.sf.DoChan("seed", func() (any, error) {
		if s.seeded.Load() {
			return nil, nil
		}
		resp, err := s.users.ListUsers(ctx, &identityv1.ListUsersRequest{
			Filter:      fmt.Sprintf("email = %s", strconv.Quote(s.canonicalEmail)),
			ShowDeleted: true,
			PageSize:    2,
		})
		if err != nil {
			return nil, fmt.Errorf("lookup bootstrap admin user in Identity: %w", err)
		}

		hasSuperAdmin, err := s.seedRepo.HasSuperAdmin(ctx)
		if err != nil {
			return nil, fmt.Errorf("check existing OpenFGA super_admin: %w", err)
		}
		if hasSuperAdmin {
			s.log.InfoContext(ctx, "existing platform super_admin found in OpenFGA; skipping bootstrap seed")
			s.seeded.Store(true)
			return nil, nil
		}

		var matched []*identityv1.User
		for _, candidate := range resp.GetUsers() {
			if security.NormalizeEmail(candidate.GetEmail()) == s.canonicalEmail {
				matched = append(matched, candidate)
			}
		}
		if len(matched) == 0 {
			s.log.InfoContext(ctx, "bootstrap admin user not registered in Identity yet; will retry on login callback", "email", s.displayEmail)
			return nil, nil
		}
		if len(matched) > 1 {
			return nil, fmt.Errorf("ambiguous Identity users matched bootstrap_admin_email")
		}

		target := matched[0]
		if target.GetDeleteTime() != nil {
			s.log.WarnContext(ctx, "bootstrap admin user is soft-deleted in Identity; skipping seed", "user_id", target.GetUserId())
			return nil, nil
		}
		if target.GetUserId() == "" {
			return nil, fmt.Errorf("matched Identity user has empty user_id")
		}

		if err := s.seedRepo.EnsureAdminTuple(ctx, target.GetUserId()); err != nil {
			return nil, fmt.Errorf("ensure OpenFGA admin tuple: %w", err)
		}
		s.seeded.Store(true)
		return nil, nil
	})

	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		return res.Err
	}
}
