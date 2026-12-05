package oidc

import (
	"context"
	"crypto/subtle"
	"fmt"
	"slices"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthaccesstoken"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthclient"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthclientsecret"
	"github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type clientAuthTransportKey struct{}

func withClientAuthTransport(ctx context.Context, method string) context.Context {
	return context.WithValue(ctx, clientAuthTransportKey{}, method)
}

func clientAuthTransportFromContext(ctx context.Context) (string, bool) {
	method, ok := ctx.Value(clientAuthTransportKey{}).(string)
	return method, ok
}

func (storage *OIDCStorage) GetClientByClientID(ctx context.Context, clientID string) (op.Client, error) {
	entity, err := storage.client.OAuthClient.Query().Where(oauthclient.IDEQ(clientID)).Only(ctx)
	if entmodel.IsNotFound(err) {
		if storage.cimd.IsClientID(clientID) {
			meta, resolveErr := storage.cimd.Resolve(ctx, clientID)
			if resolveErr != nil {
				return nil, oidc.ErrInvalidClient().WithDescription("client metadata document could not be verified")
			}
			return newCIMDClient(meta), nil
		}
		return nil, storageNotFoundError{cause: fmt.Errorf("OAuth client %q not found", clientID)}
	}
	if err != nil {
		return nil, fmt.Errorf("query OAuth client: %w", err)
	}
	if entity.Status != biz.ClientStatusActive {
		return nil, storageNotFoundError{cause: fmt.Errorf("OAuth client %q is inactive", clientID)}
	}
	return &client{entity: entity}, nil
}

func (storage *OIDCStorage) AuthorizeClientIDSecret(ctx context.Context, clientID, clientSecret string) error {
	if clientID == "" || clientSecret == "" {
		return fmt.Errorf("OAuth client credentials rejected")
	}
	entity, err := storage.client.OAuthClient.Query().Where(oauthclient.IDEQ(clientID)).Only(ctx)
	if entmodel.IsNotFound(err) {
		return storageNotFoundError{cause: fmt.Errorf("OAuth client %q not found", clientID)}
	}
	if err != nil {
		return fmt.Errorf("query OAuth client secret: %w", err)
	}
	if entity.Status != biz.ClientStatusActive {
		return fmt.Errorf("OAuth client %q is inactive", clientID)
	}
	if entity.TokenEndpointAuthMethod == biz.AuthMethodNone {
		return fmt.Errorf("public OAuth client %q does not accept secrets", clientID)
	}
	if transportMethod, ok := clientAuthTransportFromContext(ctx); ok && transportMethod != entity.TokenEndpointAuthMethod {
		return fmt.Errorf("OAuth client authentication method mismatch")
	}

	now := storage.now().UTC()
	secrets, err := storage.client.OAuthClientSecret.Query().
		Where(
			oauthclientsecret.ClientIDEQ(clientID),
			oauthclientsecret.Or(
				oauthclientsecret.ExpiresTimeIsNil(),
				oauthclientsecret.ExpiresTimeGT(now),
			),
		).
		All(ctx)
	if err != nil {
		return fmt.Errorf("query OAuth client secrets: %w", err)
	}
	if len(secrets) == 0 {
		return fmt.Errorf("OAuth client credentials rejected")
	}

	candidateHash := []byte(biz.HashOpaqueSecret(clientSecret))
	matched := 0
	var matchedSecretID string
	for _, sec := range secrets {
		cmp := subtle.ConstantTimeCompare(candidateHash, []byte(sec.SecretHash))
		if cmp == 1 {
			matchedSecretID = sec.ID
		}
		matched |= cmp
	}
	if matched != 1 {
		return fmt.Errorf("OAuth client credentials rejected")
	}
	_, _ = storage.client.OAuthClientSecret.UpdateOneID(matchedSecretID).
		SetLastUsedTime(now).
		Save(ctx)
	return nil
}

func (storage *OIDCStorage) SetUserinfoFromScopes(
	context.Context,
	*oidc.UserInfo,
	string,
	string,
	[]string,
) error {
	return nil
}

func (storage *OIDCStorage) SetUserinfoFromToken(
	ctx context.Context,
	userinfo *oidc.UserInfo,
	tokenID, subject, _ string,
) error {
	token, err := storage.activeAccessToken(ctx, tokenID, subject)
	if err != nil {
		return err
	}
	if token.ActorType != oauthaccesstoken.ActorTypeHuman {
		return storageNotFoundError{cause: fmt.Errorf("UserInfo requires a user access token")}
	}
	return storage.populateUserinfo(ctx, userinfo, token.Subject, token.ClientID, token.Scopes)
}

func (storage *OIDCStorage) SetIntrospectionFromToken(
	ctx context.Context,
	introspection *oidc.IntrospectionResponse,
	tokenID, subject, clientID string,
) error {
	token, err := storage.activeAccessToken(ctx, tokenID, subject)
	if err != nil {
		return err
	}
	if clientID == "" || token.ClientID != clientID {
		return storageNotFoundError{cause: fmt.Errorf("OAuth access token does not belong to introspecting client")}
	}
	if token.ActorType == oauthaccesstoken.ActorTypeService || token.ActorType == oauthaccesstoken.ActorTypeServiceAccount {
		introspection.Active = true
		introspection.Subject = token.Subject
		introspection.ClientID = token.ClientID
		introspection.Audience = slices.Clone(token.Audiences)
		introspection.Scope = slices.Clone(token.Scopes)
		introspection.TokenType = string(oidc.BearerToken)
		introspection.IssuedAt = oidc.FromTime(token.IssuedTime)
		introspection.Expiration = oidc.FromTime(token.ExpiresTime)
		introspection.JWTID = token.ID
		return nil
	}
	session, err := storage.client.OAuthTokenSession.Get(ctx, token.TokenSessionID)
	if err != nil {
		return fmt.Errorf("query OAuth token session for introspection: %w", err)
	}
	userinfo := new(oidc.UserInfo)
	if err := storage.populateUserinfo(ctx, userinfo, token.Subject, token.ClientID, token.Scopes); err != nil {
		return err
	}
	introspection.Active = true
	introspection.Scope = slices.Clone(token.Scopes)
	introspection.ClientID = token.ClientID
	introspection.TokenType = string(oidc.BearerToken)
	introspection.Expiration = oidc.FromTime(token.ExpiresTime)
	introspection.IssuedAt = oidc.FromTime(token.IssuedTime)
	introspection.AuthTime = oidc.FromTime(session.AuthTime)
	introspection.Subject = token.Subject
	if len(token.Audiences) > 0 {
		introspection.Audience = slices.Clone(token.Audiences)
	} else {
		introspection.Audience = []string{token.ClientID}
	}
	introspection.AuthenticationMethodsReferences = slices.Clone(session.Amr)
	introspection.JWTID = token.ID
	introspection.SetUserInfo(userinfo)
	return nil
}
func (storage *OIDCStorage) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return map[string]any{}, nil
}
func (storage *OIDCStorage) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, storageNotFoundError{cause: fmt.Errorf("client signing key not found")}
}
func (storage *OIDCStorage) ValidateJWTProfileScopes(context.Context, string, []string) ([]string, error) {
	return nil, fmt.Errorf("JWT profile grant is unsupported")
}
func (storage *OIDCStorage) SetUserinfoFromRequest(
	ctx context.Context,
	userinfo *oidc.UserInfo,
	request op.IDTokenRequest,
	scopes []string,
) error {
	return storage.populateUserinfo(ctx, userinfo, request.GetSubject(), request.GetClientID(), scopes)
}
