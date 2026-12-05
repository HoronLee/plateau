package oidc

import (
	"context"
	"slices"

	"github.com/Servora-Kit/plateau/security"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type serviceTokenRequest struct {
	clientID          string
	subject           string
	actorType         security.ActorType
	scopes, audiences []string
}

func (request *serviceTokenRequest) GetSubject() string    { return request.subject }
func (request *serviceTokenRequest) GetScopes() []string   { return slices.Clone(request.scopes) }
func (request *serviceTokenRequest) GetAudience() []string { return slices.Clone(request.audiences) }

func (storage *OIDCStorage) ClientCredentials(ctx context.Context, id, secret string) (op.Client, error) {
	if err := storage.AuthorizeClientIDSecret(ctx, id, secret); err != nil {
		return nil, err
	}
	return storage.GetClientByClientID(ctx, id)
}

func (storage *OIDCStorage) ClientCredentialsTokenRequest(ctx context.Context, id string, scopes []string) (op.TokenRequest, error) {
	application, err := storage.GetClientByClientID(ctx, id)
	if err != nil {
		return nil, err
	}
	registeredClient, ok := application.(*client)
	if !ok {
		return nil, oidc.ErrUnauthorizedClient()
	}
	registered := registeredClient.entity
	if !slices.Contains(registered.AllowedGrantTypes, string(oidc.GrantTypeClientCredentials)) || len(registered.Audiences) == 0 {
		return nil, oidc.ErrUnauthorizedClient()
	}
	audiences, err := narrowResources(registered.Audiences, requestedResourcesFromContext(ctx))
	if err != nil {
		return nil, err
	}
	for _, scope := range scopes {
		if !application.IsScopeAllowed(scope) {
			return nil, oidc.ErrInvalidScope()
		}
	}
	actorType := security.ActorType(registered.ActorType)
	if actorType == "" {
		actorType = security.ActorTypeService
	}
	subject := id
	if actorType == security.ActorTypeServiceAccount {
		if registered.SubjectID == nil || *registered.SubjectID == "" {
			return nil, oidc.ErrUnauthorizedClient()
		}
		subject = *registered.SubjectID
	}
	return &serviceTokenRequest{
		clientID:  id,
		subject:   subject,
		actorType: actorType,
		scopes:    slices.Clone(scopes),
		audiences: audiences,
	}, nil
}

func (storage *OIDCStorage) GetPrivateClaimsFromRequest(_ context.Context, request op.TokenRequest, _ []string) (map[string]any, error) {
	if svcReq, ok := request.(*serviceTokenRequest); ok {
		actorType := svcReq.actorType
		if actorType == "" {
			actorType = security.ActorTypeService
		}
		return map[string]any{"token_use": "access", "actor_type": string(actorType)}, nil
	}
	return map[string]any{"token_use": "access", "actor_type": string(security.ActorTypeHuman)}, nil
}

var _ op.ClientCredentialsStorage = (*OIDCStorage)(nil)
var _ op.CanGetPrivateClaimsFromRequest = (*OIDCStorage)(nil)
