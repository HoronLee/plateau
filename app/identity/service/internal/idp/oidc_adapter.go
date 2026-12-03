package idp

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	"github.com/zitadel/oidc/v3/pkg/client/rp"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"golang.org/x/oauth2"
)

type nonceContextKey struct{}

func withNonce(ctx context.Context, nonce string) context.Context {
	return context.WithValue(ctx, nonceContextKey{}, nonce)
}

func nonceFromContext(ctx context.Context) string {
	val, _ := ctx.Value(nonceContextKey{}).(string)
	return val
}

type oidcAdapter struct {
	rp     rp.RelyingParty
	scopes []string
}

func newOIDCAdapter(
	ctx context.Context,
	issuer, clientID, clientSecret, redirectURI string,
	scopes []string,
	httpClient *http.Client,
) (*oidcAdapter, error) {
	normIssuer, err := biz.NormalizeExternalOIDCIssuer(issuer)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", biz.ErrInvalidIdpConfig, err)
	}
	relyingParty, err := rp.NewRelyingPartyOIDC(
		ctx,
		normIssuer,
		clientID,
		clientSecret,
		redirectURI,
		slices.Clone(scopes),
		rp.WithHTTPClient(httpClient),
		rp.WithAuthStyle(oauth2.AuthStyleInHeader),
		rp.WithSigningAlgsFromDiscovery(),
		rp.WithVerifierOpts(rp.WithNonce(nonceFromContext)),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: OIDC discovery failed: %w", biz.ErrIdpUnavailable, err)
	}
	return &oidcAdapter{
		rp:     relyingParty,
		scopes: slices.Clone(scopes),
	}, nil
}

func (a *oidcAdapter) AuthURL(state, nonce, codeVerifier string) string {
	return rp.AuthURL(
		state,
		a.rp,
		rp.WithCodeChallenge(oidc.NewSHACodeChallenge(codeVerifier)),
		func() []oauth2.AuthCodeOption {
			return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("nonce", nonce)}
		},
	)
}

func (a *oidcAdapter) Exchange(ctx context.Context, code, nonce, codeVerifier string) (*biz.ExternalIdentity, error) {
	tokens, err := rp.CodeExchange[*oidc.IDTokenClaims](withNonce(ctx, nonce), code, a.rp, rp.WithCodeVerifier(codeVerifier))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, classifyUpstreamError(err)
	}
	if tokens == nil || tokens.IDTokenClaims == nil {
		return nil, fmt.Errorf("%w: missing verified id_token claims", ErrHandshakeInvalid)
	}

	idClaims := tokens.IDTokenClaims
	subject := strings.TrimSpace(idClaims.GetSubject())
	if subject == "" || subtle.ConstantTimeCompare([]byte(idClaims.GetNonce()), []byte(nonce)) != 1 {
		return nil, fmt.Errorf("%w: invalid subject or nonce claim", ErrHandshakeInvalid)
	}

	email := strings.TrimSpace(idClaims.Email)
	emailVerified := bool(idClaims.EmailVerified)
	name := strings.TrimSpace(idClaims.Name)
	nickname := strings.TrimSpace(idClaims.Nickname)
	if nickname == "" {
		nickname = strings.TrimSpace(idClaims.PreferredUsername)
	}
	picture := strings.TrimSpace(idClaims.Picture)

	needsUserinfo := (slices.Contains(a.scopes, oidc.ScopeEmail) && email == "") ||
		(slices.Contains(a.scopes, oidc.ScopeProfile) && name == "" && nickname == "" && picture == "")
	if needsUserinfo && a.rp.UserinfoEndpoint() != "" && tokens.AccessToken != "" {
		tokenType := tokens.TokenType
		if tokenType == "" {
			tokenType = oidc.BearerToken
		}
		info, err := rp.Userinfo[*oidc.UserInfo](ctx, tokens.AccessToken, tokenType, subject, a.rp)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, rp.ErrUserInfoSubNotMatching) {
				return nil, fmt.Errorf("%w: userinfo subject mismatch", ErrHandshakeInvalid)
			}
			return nil, classifyUpstreamError(err)
		}
		if info != nil {
			if email == "" {
				email = strings.TrimSpace(info.Email)
				emailVerified = bool(info.EmailVerified)
			}
			if name == "" {
				name = strings.TrimSpace(info.Name)
			}
			if nickname == "" {
				nickname = strings.TrimSpace(info.Nickname)
				if nickname == "" {
					nickname = strings.TrimSpace(info.PreferredUsername)
				}
			}
			if picture == "" {
				picture = strings.TrimSpace(info.Picture)
			}
		}
	}

	return &biz.ExternalIdentity{
		Subject:       subject,
		Email:         email,
		EmailVerified: emailVerified,
		Name:          name,
		Nickname:      nickname,
		Picture:       picture,
	}, nil
}
