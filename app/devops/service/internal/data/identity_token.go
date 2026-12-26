package data

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/Servora-Kit/servora/security/loopback"
)

const maxOAuthTokenResponseSize = 1 << 20

type identityTokenExchanger struct {
	identityInternalURL string
	cloudAPIAudience    string
	httpClient          *http.Client
}

type oauthTokenReply struct {
	AccessToken string `json:"access_token"`
}

// NewIdentityTokenExchanger constructs the outbound client exchanging service-account credentials at Identity /oauth/token.
func NewIdentityTokenExchanger(
	cfg *conf.Devops,
	jwtAuthnCfg *jwtconfpb.JwtAuthnConfig,
) (biz.IdentityTokenExchanger, error) {
	normCfg, err := biz.NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	identityURL := strings.TrimRight(strings.TrimSpace(normCfg.GetIdentityInternalUrl()), "/")
	if identityURL == "" {
		return nil, fmt.Errorf("devops identity token exchanger: identity_internal_url is required")
	}
	audience := strings.TrimSpace(jwtAuthnCfg.GetAudience())
	if audience == "" {
		return nil, fmt.Errorf("devops identity token exchanger: cloud API audience is required")
	}
	return &identityTokenExchanger{
		identityInternalURL: identityURL,
		cloudAPIAudience:    audience,
		httpClient:          loopback.NewHTTPClient(5 * time.Second),
	}, nil
}

func (e *identityTokenExchanger) ExchangeServiceAccountToken(ctx context.Context, clientID, clientSecret string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("resource", e.cloudAPIAudience)

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		e.identityInternalURL+"/oauth/token",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return "", fmt.Errorf("%w: %v", biz.ErrIdentityUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(clientID, clientSecret)

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", biz.ErrIdentityUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOAuthTokenResponseSize))
	if err != nil {
		return "", fmt.Errorf("%w: %v", biz.ErrIdentityUnavailable, err)
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", biz.ErrInvalidCredentials
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: identity returned status %d", biz.ErrIdentityUnavailable, resp.StatusCode)
	}

	var parsed oauthTokenReply
	if err := json.Unmarshal(body, &parsed); err != nil || strings.TrimSpace(parsed.AccessToken) == "" {
		return "", fmt.Errorf("%w: malformed oauth token payload", biz.ErrIdentityUnavailable)
	}
	return parsed.AccessToken, nil
}
