package data

import (
	"context"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oidcauthorizationrequest"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/oidc/cimd"
)

type pendingClientMeta struct {
	ID          string
	DisplayName string
	LogoURI     string
	Trusted     bool
}

func ensureActiveOAuthClientTx(
	ctx context.Context,
	tx *entmodel.Tx,
	cimdResolver *cimd.Resolver,
	clientID string,
) (bool, error) {
	oauthClient, err := tx.OAuthClient.Get(ctx, clientID)
	if err == nil {
		if oauthClient.Status != biz.ClientStatusActive {
			return false, biz.ErrOAuthGrantInvalid
		}
		return oauthClient.Trusted, nil
	}
	if entmodel.IsNotFound(err) {
		if cimdResolver.IsClientID(clientID) {
			return false, nil
		}
		return false, biz.ErrOAuthGrantInvalid
	}
	return false, translateEntError(err)
}

func loadPendingOIDCRequestAndClient(
	ctx context.Context,
	client *entmodel.Client,
	cimdResolver *cimd.Resolver,
	requestID string,
	lock bool,
	resolveRemote bool,
	now time.Time,
) (*entmodel.OIDCAuthorizationRequest, pendingClientMeta, error) {
	if requestID == "" {
		return nil, pendingClientMeta{}, biz.ErrNotFound
	}
	query := client.OIDCAuthorizationRequest.Query().
		Where(
			oidcauthorizationrequest.IDEQ(requestID),
			oidcauthorizationrequest.DoneEQ(false),
			oidcauthorizationrequest.ExpiresTimeGT(now),
		)
	if lock {
		query = query.ForUpdate()
	}
	entity, err := query.Only(ctx)
	if err != nil {
		return nil, pendingClientMeta{}, translateEntError(err)
	}

	oauthClient, err := client.OAuthClient.Get(ctx, entity.ClientID)
	if err == nil {
		if oauthClient.Status != biz.ClientStatusActive {
			return nil, pendingClientMeta{}, biz.ErrNotFound
		}
		return entity, pendingClientMeta{
			ID:          oauthClient.ID,
			DisplayName: oauthClient.DisplayName,
			LogoURI:     derefString(oauthClient.LogoURI),
			Trusted:     oauthClient.Trusted,
		}, nil
	}
	if !entmodel.IsNotFound(err) {
		return nil, pendingClientMeta{}, translateEntError(err)
	}
	if !cimdResolver.IsClientID(entity.ClientID) {
		return nil, pendingClientMeta{}, biz.ErrNotFound
	}
	if !resolveRemote {
		return entity, pendingClientMeta{
			ID:          entity.ClientID,
			DisplayName: entity.ClientID,
			Trusted:     false,
		}, nil
	}
	meta, err := cimdResolver.Resolve(ctx, entity.ClientID)
	if err != nil {
		return nil, pendingClientMeta{}, biz.ErrNotFound
	}
	return entity, pendingClientMeta{
		ID:          meta.ClientID,
		DisplayName: meta.DisplayName(),
		LogoURI:     meta.LogoURI,
		Trusted:     false,
	}, nil
}

func toAuthFlowOIDCContext(client pendingClientMeta) *identityv1.AuthFlowOidcContext {
	return &identityv1.AuthFlowOidcContext{
		ClientId:   client.ID,
		ClientName: client.DisplayName,
		LogoUri:    client.LogoURI,
	}
}
