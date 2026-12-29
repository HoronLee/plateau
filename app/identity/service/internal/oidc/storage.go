package oidc

import (
	"context"
	"fmt"
	"time"

	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oidcsigningkey"
	"github.com/HoronLee/plateau/app/identity/service/internal/oidc/cimd"
)

// GroupsResolver resolves OIDC "groups" claim values for a human user and target OAuth client.
type GroupsResolver = biz.OIDCGroupsResolver

// StorageOption configures optional dependencies on OIDCStorage.
type StorageOption func(*OIDCStorage)

// WithGroupsResolver attaches an optional OIDC "groups" claim resolver.
func WithGroupsResolver(resolver GroupsResolver) StorageOption {
	return func(storage *OIDCStorage) {
		storage.groups = resolver
	}
}

// OIDCStorage adapts Identity persistence to ZITADEL's OpenID Provider interfaces.
type OIDCStorage struct {
	tokens                biz.OAuthRepo
	serviceAccessTokenTTL time.Duration
	authRequestTTL        time.Duration
	insecure              bool
	allowedResources      []string
	cimd                  *cimd.Resolver
	groups                GroupsResolver
	client                *entmodel.Client
	now                   func() time.Time
	signingPrivate        *signingKey
	signingPublicJWK      string
}

func NewOIDCStorage(
	client *entmodel.Client,
	config *identityconf.OIDC,
	tokens biz.OAuthRepo,
	cimdResolver *cimd.Resolver,
	opts ...StorageOption,
) (*OIDCStorage, error) {
	if client == nil {
		return nil, fmt.Errorf("OIDC Ent client is nil")
	}
	if config == nil || tokens == nil || cimdResolver == nil {
		return nil, fmt.Errorf("OIDC configuration is nil")
	}
	if err := config.Apply(); err != nil {
		return nil, fmt.Errorf("OIDC storage config: %w", err)
	}
	_, insecure, err := biz.NormalizeOIDCIssuer(config.GetIssuer())
	if err != nil {
		return nil, err
	}
	allowedResources, err := NormalizeAllowedResources(config.GetAllowedResources(), insecure)
	if err != nil {
		return nil, err
	}
	privateKey, keyID, publicJWK, err := LoadSigningKey(config.GetSigningKeyPath())
	if err != nil {
		return nil, err
	}
	ttlConfig := config.GetServiceAccessTokenTtl()
	if err := ttlConfig.CheckValid(); err != nil {
		return nil, err
	}
	ttl := ttlConfig.AsDuration()
	if ttl <= 0 {
		return nil, fmt.Errorf("OIDC service access token TTL must be positive")
	}
	authReqTTLConfig := config.GetAuthRequestTtl()
	if err := authReqTTLConfig.CheckValid(); err != nil {
		return nil, err
	}
	authReqTTL := authReqTTLConfig.AsDuration()
	if authReqTTL <= 0 {
		return nil, fmt.Errorf("OIDC authorization request TTL must be positive")
	}
	storage := &OIDCStorage{
		tokens:                tokens,
		serviceAccessTokenTTL: ttl,
		authRequestTTL:        authReqTTL,
		insecure:              insecure,
		allowedResources:      allowedResources,
		cimd:                  cimdResolver,
		client:                client,
		now:                   time.Now,
		signingPrivate:        &signingKey{id: keyID, key: privateKey},
		signingPublicJWK:      publicJWK,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(storage)
		}
	}
	return storage, nil
}

func (storage *OIDCStorage) Health(ctx context.Context) error {
	now := storage.now().UTC()
	exists, err := storage.client.OIDCSigningKey.Query().
		Where(
			oidcsigningkey.IDEQ(storage.signingPrivate.id),
			oidcsigningkey.NotBeforeTimeLTE(now),
			oidcsigningkey.ExpiresTimeGT(now),
			oidcsigningkey.RevokedTimeIsNil(),
		).
		Exist(ctx)
	if err != nil {
		return fmt.Errorf("check OIDC signing key metadata: %w", err)
	}
	if !exists {
		return fmt.Errorf("active OIDC signing key metadata not found")
	}
	return nil
}
