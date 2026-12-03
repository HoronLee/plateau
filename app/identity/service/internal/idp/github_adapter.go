package idp

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	"github.com/google/go-github/v93/github"
	"github.com/zitadel/oidc/v3/pkg/client/rp"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/endpoints"
)

type githubAdapter struct {
	rp         rp.RelyingParty
	httpClient *http.Client
}

func newGitHubAdapter(
	clientID, clientSecret, redirectURI string,
	scopes []string,
	httpClient *http.Client,
) (*githubAdapter, error) {
	oauthCfg := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURI,
		Scopes:       slices.Clone(scopes),
		Endpoint:     endpoints.GitHub,
	}
	relyingParty, err := rp.NewRelyingPartyOAuth(
		oauthCfg,
		rp.WithHTTPClient(httpClient),
	)
	if err != nil {
		return nil, fmt.Errorf("create GitHub OAuth relying party: %w", err)
	}
	return &githubAdapter{
		rp:         relyingParty,
		httpClient: httpClient,
	}, nil
}

func (a *githubAdapter) AuthURL(state, _, codeVerifier string) string {
	return rp.AuthURL(
		state,
		a.rp,
		rp.WithCodeChallenge(oidc.NewSHACodeChallenge(codeVerifier)),
	)
}

func (a *githubAdapter) Exchange(ctx context.Context, code, _, codeVerifier string) (*biz.ExternalIdentity, error) {
	tokens, err := rp.CodeExchange[*oidc.IDTokenClaims](ctx, code, a.rp, rp.WithCodeVerifier(codeVerifier))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, classifyUpstreamError(err)
	}
	if tokens == nil || strings.TrimSpace(tokens.AccessToken) == "" {
		return nil, fmt.Errorf("%w: missing GitHub access token", ErrHandshakeInvalid)
	}

	ghClient, err := github.NewClient(
		github.WithHTTPClient(a.httpClient),
		github.WithAuthToken(tokens.AccessToken),
	)
	if err != nil {
		return nil, fmt.Errorf("create GitHub REST client: %w", err)
	}
	ghUser, userResp, err := ghClient.Users.Get(ctx, "")
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if userResp != nil && userResp.StatusCode >= http.StatusInternalServerError {
			return nil, fmt.Errorf("%w: GitHub Users.Get returned %d", biz.ErrIdpUnavailable, userResp.StatusCode)
		}
		return nil, classifyUpstreamError(err)
	}
	if ghUser == nil || ghUser.GetID() <= 0 {
		return nil, fmt.Errorf("%w: missing GitHub numeric user ID", ErrHandshakeInvalid)
	}

	email := strings.TrimSpace(ghUser.GetEmail())
	emailVerified := false

	emails, emailResp, err := ghClient.Users.ListEmails(ctx, nil)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if emailResp != nil && emailResp.StatusCode >= http.StatusInternalServerError {
			return nil, fmt.Errorf("%w: GitHub Users.ListEmails returned %d", biz.ErrIdpUnavailable, emailResp.StatusCode)
		}
		if emailResp == nil || (emailResp.StatusCode != http.StatusForbidden && emailResp.StatusCode != http.StatusNotFound) {
			return nil, classifyUpstreamError(err)
		}
	} else {
		selectedEmail, verified := selectGitHubEmail(emails)
		if selectedEmail != "" {
			email = selectedEmail
			emailVerified = verified
		}
	}

	return &biz.ExternalIdentity{
		Subject:       strconv.FormatInt(ghUser.GetID(), 10),
		Email:         email,
		EmailVerified: emailVerified,
		Name:          strings.TrimSpace(ghUser.GetName()),
		Nickname:      strings.TrimSpace(ghUser.GetLogin()),
		Picture:       strings.TrimSpace(ghUser.GetAvatarURL()),
	}, nil
}

func selectGitHubEmail(emails []*github.UserEmail) (string, bool) {
	for _, item := range emails {
		if trimmed := strings.TrimSpace(item.GetEmail()); trimmed != "" && item.GetPrimary() && item.GetVerified() {
			return trimmed, true
		}
	}
	for _, item := range emails {
		if trimmed := strings.TrimSpace(item.GetEmail()); trimmed != "" && item.GetVerified() {
			return trimmed, true
		}
	}
	for _, item := range emails {
		if trimmed := strings.TrimSpace(item.GetEmail()); trimmed != "" {
			return trimmed, false
		}
	}
	return "", false
}
