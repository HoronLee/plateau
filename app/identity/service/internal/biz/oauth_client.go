package biz

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	"github.com/HoronLee/plateau/security"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	clientIDSlugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	customSchemePattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
)

// OAuthClientRepo is the persistence port for OAuth 2.0 / OIDC client management.
type OAuthClientRepo interface {
	Create(ctx context.Context, resource *identityv1.OAuthClient, initialSecret *identityv1.OAuthClientSecret, secretHash string, now time.Time) (*identityv1.OAuthClient, error)
	Get(ctx context.Context, clientID string) (*identityv1.OAuthClient, error)
	List(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*identityv1.OAuthClient], error)
	Update(ctx context.Context, clientID string, resource *identityv1.OAuthClient, mask *fieldmaskpb.FieldMask, expectedEtag string, now time.Time) (*identityv1.OAuthClient, error)
	UpdateStatus(ctx context.Context, clientID, expectedEtag string, status identityv1.ClientStatus, now time.Time) (*identityv1.OAuthClient, error)
	Delete(ctx context.Context, clientID, expectedEtag string, now time.Time) error
	CreateSecret(ctx context.Context, clientID string, secret *identityv1.OAuthClientSecret, secretHash string, now time.Time) (*identityv1.OAuthClientSecret, error)
	DeleteSecret(ctx context.Context, clientID, secretID string, now time.Time) error
}

// OAuthClientUsecase owns dynamic OAuth client CRUD, secret lifecycle, and static client immutability.
type OAuthClientUsecase struct {
	clients OAuthClientRepo
}

// NewOAuthClientUsecase constructs the dynamic OAuth client management usecase.
func NewOAuthClientUsecase(clients OAuthClientRepo) (*OAuthClientUsecase, error) {
	if clients == nil {
		return nil, fmt.Errorf("oauth client: repository dependency is nil")
	}
	return &OAuthClientUsecase{clients: clients}, nil
}

// RegisterOAuthClient validates and persists a dynamic OAuth client, generating a one-time secret when confidential unless skipInitialSecret is set.
func (uc *OAuthClientUsecase) RegisterOAuthClient(
	ctx context.Context,
	customClientID string,
	prepared corecrud.PreparedCreate[*identityv1.OAuthClient],
	initialSecretName string,
	skipInitialSecret bool,
) (*identityv1.OAuthClient, string, error) {
	now := time.Now().UTC()
	input := prepared.Resource()
	isServiceAccount := input.GetActorType() == identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT

	clientID := customClientID
	if clientID != "" {
		validSAID := isServiceAccount && strings.HasPrefix(clientID, "sa_") && isValidSubjectID(strings.TrimPrefix(clientID, "sa_"))
		if !ValidateClientIDSlug(clientID) && !validSAID {
			return nil, "", fmt.Errorf("%w: client_id %q must be 1-63 lowercase alphanumeric or hyphen characters", ErrInvalidClientConfig, clientID)
		}
	} else if isServiceAccount {
		subj := strings.TrimSpace(input.GetSubjectId())
		if !isValidSubjectID(subj) {
			return nil, "", fmt.Errorf("%w: service_account client requires a valid non-empty subject_id", ErrInvalidClientConfig)
		}
		clientID = "sa_" + subj
	} else {
		generated, err := NewGeneratedClientID()
		if err != nil {
			return nil, "", err
		}
		clientID = generated
	}

	toCreate, err := ValidateAndNormalizeOAuthClient(
		clientID,
		input,
		identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC,
		identityv1.ClientStatus_CLIENT_STATUS_ACTIVE,
	)
	if err != nil {
		return nil, "", err
	}

	var (
		initialSecret *identityv1.OAuthClientSecret
		secretHash    string
		rawSecret     string
	)
	if toCreate.GetTokenEndpointAuthMethod() != identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE && !skipInitialSecret {
		initialSecret, rawSecret, secretHash, err = newClientSecretRecord(initialSecretName, nil, now)
		if err != nil {
			return nil, "", err
		}
	}

	created, err := uc.clients.Create(ctx, toCreate, initialSecret, secretHash, now)
	if err != nil {
		return nil, "", err
	}
	return created, rawSecret, nil
}

// GetOAuthClient returns one static or dynamic OAuth client by resource name.
func (uc *OAuthClientUsecase) GetOAuthClient(ctx context.Context, name identityv1.OAuthClientName) (*identityv1.OAuthClient, error) {
	return uc.clients.Get(ctx, name.OauthClient)
}

// ListOAuthClients lists static and dynamic OAuth clients.
func (uc *OAuthClientUsecase) ListOAuthClients(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*identityv1.OAuthClient], error) {
	return uc.clients.List(ctx, query)
}

// UpdateOAuthClient updates mutable fields of a dynamic OAuth client while enforcing optimistic concurrency and matrix invariants.
func (uc *OAuthClientUsecase) UpdateOAuthClient(
	ctx context.Context,
	name identityv1.OAuthClientName,
	prepared corecrud.PreparedUpdate[*identityv1.OAuthClient],
) (*identityv1.OAuthClient, error) {
	now := time.Now().UTC()
	current, err := uc.clients.Get(ctx, name.OauthClient)
	if err != nil {
		return nil, err
	}
	if current.GetSource() == identityv1.ClientSource_CLIENT_SOURCE_STATIC {
		return nil, ErrStaticClientImmutable
	}
	expectedEtag := prepared.Etag()
	if expectedEtag == "" || expectedEtag != current.GetEtag() {
		return nil, ErrClientEtagMismatch
	}
	if err := prepared.ValidateImmutable(current); err != nil {
		return nil, err
	}

	writeMask := prepared.WriteMask()
	merged := mergeOAuthClientUpdate(current, prepared.Resource(), writeMask)
	normalizedProto, err := ValidateAndNormalizeOAuthClient(
		current.GetClientId(),
		merged,
		current.GetSource(),
		current.GetStatus(),
	)
	if err != nil {
		return nil, err
	}

	if normalizedProto.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT &&
		normalizedProto.GetTokenEndpointAuthMethod() != identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE &&
		countActiveSecrets(current.GetSecrets(), now) == 0 {
		return nil, fmt.Errorf("%w: confidential client requires at least one active secret", ErrInvalidClientConfig)
	}

	effectiveMask := proto.CloneOf(writeMask)
	if prepared.Has(identityv1.OAuthClientUpdateFields.AllowedGrantTypes) &&
		!prepared.Has(identityv1.OAuthClientFields.AllowedResponseTypes) {
		effectiveMask.Paths = append(effectiveMask.Paths, identityv1.OAuthClientFields.AllowedResponseTypes.String())
	}

	updated, err := uc.clients.Update(ctx, name.OauthClient, normalizedProto, effectiveMask, expectedEtag, now)
	if errors.Is(err, ErrMutationMiss) {
		return nil, ErrClientEtagMismatch
	}
	return updated, err
}

// DisableOAuthClient disables a dynamic OAuth client and cascades token/flow revocation.
func (uc *OAuthClientUsecase) DisableOAuthClient(ctx context.Context, name identityv1.OAuthClientName, expectedEtag string) (*identityv1.OAuthClient, error) {
	return uc.updateStatus(ctx, name, expectedEtag, identityv1.ClientStatus_CLIENT_STATUS_DISABLED)
}

// EnableOAuthClient re-enables a disabled dynamic OAuth client.
func (uc *OAuthClientUsecase) EnableOAuthClient(ctx context.Context, name identityv1.OAuthClientName, expectedEtag string) (*identityv1.OAuthClient, error) {
	return uc.updateStatus(ctx, name, expectedEtag, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE)
}

func (uc *OAuthClientUsecase) updateStatus(
	ctx context.Context,
	name identityv1.OAuthClientName,
	expectedEtag string,
	status identityv1.ClientStatus,
) (*identityv1.OAuthClient, error) {
	now := time.Now().UTC()
	current, err := uc.clients.Get(ctx, name.OauthClient)
	if err != nil {
		return nil, err
	}
	if current.GetSource() == identityv1.ClientSource_CLIENT_SOURCE_STATIC {
		return nil, ErrStaticClientImmutable
	}
	if status == identityv1.ClientStatus_CLIENT_STATUS_ACTIVE && current.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_DISABLED {
		return nil, ErrClientInvalidState
	}
	if expectedEtag != "" && expectedEtag != current.GetEtag() {
		return nil, ErrClientEtagMismatch
	}
	updated, err := uc.clients.UpdateStatus(ctx, name.OauthClient, current.GetEtag(), status, now)
	if errors.Is(err, ErrMutationMiss) {
		return nil, ErrClientEtagMismatch
	}
	return updated, err
}

// DeleteOAuthClient permanently deletes a dynamic OAuth client and cascades revocation of all associated artifacts.
func (uc *OAuthClientUsecase) DeleteOAuthClient(ctx context.Context, name identityv1.OAuthClientName, expectedEtag string) error {
	now := time.Now().UTC()
	current, err := uc.clients.Get(ctx, name.OauthClient)
	if err != nil {
		return err
	}
	if current.GetSource() == identityv1.ClientSource_CLIENT_SOURCE_STATIC {
		return ErrStaticClientImmutable
	}
	if expectedEtag != "" && expectedEtag != current.GetEtag() {
		return ErrClientEtagMismatch
	}
	err = uc.clients.Delete(ctx, name.OauthClient, current.GetEtag(), now)
	if errors.Is(err, ErrMutationMiss) {
		return ErrClientEtagMismatch
	}
	return err
}

// CreateOAuthClientSecret generates a CSPRNG secret for a confidential dynamic OAuth client and returns plaintext once.
func (uc *OAuthClientUsecase) CreateOAuthClientSecret(
	ctx context.Context,
	name identityv1.OAuthClientName,
	secretName string,
	expiresTime *time.Time,
) (*identityv1.OAuthClientSecret, string, error) {
	now := time.Now().UTC()
	current, err := uc.clients.Get(ctx, name.OauthClient)
	if err != nil {
		return nil, "", err
	}
	if current.GetSource() == identityv1.ClientSource_CLIENT_SOURCE_STATIC {
		return nil, "", ErrStaticClientImmutable
	}
	if current.GetTokenEndpointAuthMethod() == identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE ||
		current.GetTokenEndpointAuthMethod() == identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_UNSPECIFIED {
		return nil, "", fmt.Errorf("%w: public client cannot hold secrets", ErrInvalidClientConfig)
	}
	if len(current.GetSecrets()) >= MaxClientSecrets {
		return nil, "", ErrSecretLimitExceeded
	}
	secret, plaintext, secretHash, err := newClientSecretRecord(secretName, expiresTime, now)
	if err != nil {
		return nil, "", err
	}
	created, err := uc.clients.CreateSecret(ctx, name.OauthClient, secret, secretHash, now)
	if err != nil {
		return nil, "", err
	}
	return created, plaintext, nil
}

// DeleteOAuthClientSecret removes one secret from a confidential dynamic OAuth client while keeping >=1 active secret.
func (uc *OAuthClientUsecase) DeleteOAuthClientSecret(
	ctx context.Context,
	name identityv1.OAuthClientName,
	secretID string,
) error {
	secretID = strings.TrimSpace(secretID)
	if secretID == "" {
		return ErrNotFound
	}
	now := time.Now().UTC()
	current, err := uc.clients.Get(ctx, name.OauthClient)
	if err != nil {
		return err
	}
	if current.GetSource() == identityv1.ClientSource_CLIENT_SOURCE_STATIC {
		return ErrStaticClientImmutable
	}
	if current.GetTokenEndpointAuthMethod() == identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE {
		return fmt.Errorf("%w: public client has no secrets", ErrInvalidClientConfig)
	}
	return uc.clients.DeleteSecret(ctx, name.OauthClient, secretID, now)
}

func newClientSecretRecord(
	secretName string,
	expiresTime *time.Time,
	now time.Time,
) (*identityv1.OAuthClientSecret, string, string, error) {
	var expiresProto *timestamppb.Timestamp
	if expiresTime != nil {
		exp := expiresTime.UTC()
		if !exp.After(now) {
			return nil, "", "", fmt.Errorf("%w: secret expires_time must be in the future", ErrInvalidClientConfig)
		}
		expiresProto = timestamppb.New(exp)
	}
	secretID, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, "", "", err
	}
	plaintext, prefix, hash, err := NewClientSecret()
	if err != nil {
		return nil, "", "", err
	}
	label := strings.TrimSpace(secretName)
	if label == "" {
		label = DefaultSecretName
	}
	return &identityv1.OAuthClientSecret{
		SecretId:     secretID,
		Name:         label,
		SecretPrefix: prefix,
		ExpiresTime:  expiresProto,
		CreateTime:   timestamppb.New(now),
	}, plaintext, hash, nil
}

// ValidateSlugID checks custom identifier slug syntax (1-63 lowercase alphanumeric or hyphen chars, no leading/trailing hyphen).
func ValidateSlugID(id string) bool {
	return clientIDSlugPattern.MatchString(id)
}

// ValidateClientIDSlug checks custom dynamic client_id syntax (1-63 lowercase alphanumeric or hyphen chars, no leading/trailing hyphen).
func ValidateClientIDSlug(id string) bool {
	return ValidateSlugID(id)
}

// NewGeneratedClientID generates a random dynamic client_id ("cli_" + 24 hex chars).
func NewGeneratedClientID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate OAuth client ID: %w", err)
	}
	return "cli_" + hex.EncodeToString(raw[:]), nil
}

// NewClientSecret generates a 256-bit high-entropy client secret ("pcs_" + base64url), its 12-char prefix, and its SHA-256 digest.
func NewClientSecret() (plaintext, prefix, secretHash string, err error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", "", fmt.Errorf("generate OAuth client secret: %w", err)
	}
	plaintext = "pcs_" + base64.RawURLEncoding.EncodeToString(raw[:])
	return plaintext, SecretDisplayPrefix(plaintext), HashOpaqueSecret(plaintext), nil
}

// SecretDisplayPrefix extracts at most the first 12 ASCII characters of a client secret as a non-sensitive identifier prefix.
func SecretDisplayPrefix(secret string) string {
	if len(secret) <= 12 {
		return secret
	}
	return secret[:12]
}

// ValidateAndNormalizeOAuthClient validates and normalizes an OAuthClient protobuf message in-place into a new canonical instance.
func ValidateAndNormalizeOAuthClient(
	clientID string,
	input *identityv1.OAuthClient,
	source identityv1.ClientSource,
	status identityv1.ClientStatus,
) (*identityv1.OAuthClient, error) {
	trimmedID := strings.TrimSpace(clientID)
	if trimmedID == "" || trimmedID != clientID || strings.Contains(trimmedID, "/") {
		return nil, fmt.Errorf("%w: client_id is empty or invalid", ErrInvalidClientConfig)
	}
	displayName := strings.TrimSpace(input.GetDisplayName())
	if displayName == "" {
		return nil, fmt.Errorf("%w: display_name is required", ErrInvalidClientConfig)
	}

	var description *string
	if trimmed := strings.TrimSpace(input.GetDescription()); trimmed != "" {
		description = &trimmed
	}

	var logoURI *string
	if trimmed := strings.TrimSpace(input.GetLogoUri()); trimmed != "" {
		if err := ValidateLogoURI(trimmed); err != nil {
			return nil, err
		}
		logoURI = &trimmed
	}

	appType := input.GetApplicationType()
	appTypeStorage, err := ApplicationTypeToStorage(appType)
	if err != nil {
		return nil, err
	}
	authMethod := input.GetTokenEndpointAuthMethod()
	authMethodStorage, err := AuthMethodToStorage(authMethod)
	if err != nil {
		return nil, err
	}
	if appTypeStorage == AppTypeUserAgent && authMethodStorage != AuthMethodNone {
		return nil, fmt.Errorf("%w: user_agent client must use token_endpoint_auth_method=none", ErrInvalidClientConfig)
	}

	actorType := input.GetActorType()
	if actorType == identityv1.ClientActorType_CLIENT_ACTOR_TYPE_UNSPECIFIED {
		actorType = identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE
	}
	actorTypeStorage, err := ClientActorTypeToStorage(actorType)
	if err != nil {
		return nil, err
	}

	var subjectID *string
	if actorTypeStorage == string(security.ActorTypeServiceAccount) {
		subj := strings.TrimSpace(input.GetSubjectId())
		if !isValidSubjectID(subj) {
			return nil, fmt.Errorf("%w: service_account client requires a valid non-empty subject_id", ErrInvalidClientConfig)
		}
		if authMethodStorage == AuthMethodNone {
			return nil, fmt.Errorf("%w: service_account client must be confidential", ErrInvalidClientConfig)
		}
		subjectID = &subj
	} else if input.GetSubjectId() != "" {
		return nil, fmt.Errorf("%w: service client must not specify subject_id", ErrInvalidClientConfig)
	}

	grants := deduplicateStrings(input.GetAllowedGrantTypes())
	if len(grants) == 0 {
		return nil, fmt.Errorf("%w: allowed_grant_types must not be empty", ErrInvalidClientConfig)
	}
	for _, grant := range grants {
		switch grant {
		case GrantTypeAuthorizationCode, GrantTypeRefreshToken, GrantTypeClientCredentials:
		default:
			return nil, fmt.Errorf("%w: unsupported grant type %q", ErrInvalidClientConfig, grant)
		}
	}
	if actorTypeStorage == string(security.ActorTypeServiceAccount) && !slices.Equal(grants, []string{GrantTypeClientCredentials}) {
		return nil, fmt.Errorf("%w: service_account client must allow only client_credentials grant", ErrInvalidClientConfig)
	}

	userFlow := slices.Contains(grants, GrantTypeAuthorizationCode)
	if slices.Contains(grants, GrantTypeRefreshToken) && !userFlow {
		return nil, fmt.Errorf("%w: refresh_token grant requires authorization_code grant", ErrInvalidClientConfig)
	}

	hasClientCredentials := slices.Contains(grants, GrantTypeClientCredentials)
	if hasClientCredentials {
		if authMethodStorage == AuthMethodNone {
			return nil, fmt.Errorf("%w: public client cannot use client_credentials grant", ErrInvalidClientConfig)
		}
		if appTypeStorage != AppTypeWeb {
			return nil, fmt.Errorf("%w: client_credentials grant is only supported for web clients", ErrInvalidClientConfig)
		}
	}

	for _, audience := range input.GetAudiences() {
		if audience == "" || strings.TrimSpace(audience) != audience {
			return nil, fmt.Errorf("%w: audience is empty or contains surrounding whitespace", ErrInvalidClientConfig)
		}
	}
	audiences := deduplicateStrings(input.GetAudiences())
	if hasClientCredentials && len(audiences) == 0 {
		return nil, fmt.Errorf("%w: client_credentials grant requires non-empty audiences", ErrInvalidClientConfig)
	}

	redirectURIs := deduplicateStrings(input.GetRedirectUris())
	if userFlow && len(redirectURIs) == 0 {
		return nil, fmt.Errorf("%w: authorization_code grant requires redirect_uris", ErrInvalidClientConfig)
	}
	for _, rawURI := range redirectURIs {
		if err := ValidateClientRedirectURI(appTypeStorage, rawURI); err != nil {
			return nil, err
		}
	}

	postLogoutURIs := deduplicateStrings(input.GetPostLogoutRedirectUris())
	for _, rawURI := range postLogoutURIs {
		if err := ValidateClientRedirectURI(appTypeStorage, rawURI); err != nil {
			return nil, err
		}
	}
	if actorTypeStorage == string(security.ActorTypeServiceAccount) && (len(redirectURIs) > 0 || len(postLogoutURIs) > 0) {
		return nil, fmt.Errorf("%w: service_account client must not configure redirect_uris or post_logout_redirect_uris", ErrInvalidClientConfig)
	}

	for _, scope := range input.GetAllowedScopes() {
		if scope == "" || strings.TrimSpace(scope) != scope {
			return nil, fmt.Errorf("%w: scope is empty or contains surrounding whitespace", ErrInvalidClientConfig)
		}
	}
	scopes := deduplicateStrings(input.GetAllowedScopes())
	if userFlow {
		if !slices.Contains(scopes, "openid") {
			return nil, fmt.Errorf("%w: authorization_code client must allow the openid scope", ErrInvalidClientConfig)
		}
		for _, scope := range scopes {
			if !slices.Contains(SupportedOIDCScopes, scope) {
				return nil, fmt.Errorf("%w: unsupported scope %q", ErrInvalidClientConfig, scope)
			}
			if scope == OIDCScopeGroups && !input.GetTrusted() {
				return nil, fmt.Errorf("%w: groups scope is only allowed for trusted clients", ErrInvalidClientConfig)
			}
		}
	}

	responseTypes := []string{}
	if userFlow {
		responseTypes = []string{ResponseTypeCode}
	}

	return &identityv1.OAuthClient{
		Name:                    identityv1.NewOAuthClientName(trimmedID).MustFormat(),
		ClientId:                trimmedID,
		Source:                  source,
		Status:                  status,
		DisplayName:             &displayName,
		Description:             description,
		LogoUri:                 logoURI,
		ApplicationType:         &appType,
		TokenEndpointAuthMethod: &authMethod,
		RedirectUris:            redirectURIs,
		PostLogoutRedirectUris:  postLogoutURIs,
		AllowedGrantTypes:       grants,
		AllowedResponseTypes:    responseTypes,
		AllowedScopes:           scopes,
		Audiences:               audiences,
		Trusted:                 new(input.GetTrusted()),
		ActorType:               &actorType,
		SubjectId:               subjectID,
	}, nil
}

// ValidateClientRedirectURI enforces RFC 6749 / RFC 8252 redirect URI rules per application_type.
func ValidateClientRedirectURI(applicationType, raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return fmt.Errorf("%w: redirect URI %q must not be empty or padded with whitespace", ErrInvalidClientConfig, raw)
	}
	if strings.Contains(raw, "*") {
		return fmt.Errorf("%w: redirect URI %q wildcards are forbidden", ErrInvalidClientConfig, raw)
	}
	if strings.Contains(raw, "#") {
		return fmt.Errorf("%w: redirect URI %q must omit fragments", ErrInvalidClientConfig, raw)
	}
	colonIdx := strings.IndexByte(raw, ':')
	if colonIdx <= 0 {
		return fmt.Errorf("%w: redirect URI %q must include a scheme", ErrInvalidClientConfig, raw)
	}
	rawScheme := raw[:colonIdx]
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Fragment != "" {
		return fmt.Errorf("%w: redirect URI %q is malformed", ErrInvalidClientConfig, raw)
	}

	switch applicationType {
	case AppTypeWeb, AppTypeUserAgent:
		if parsed.Host == "" {
			return fmt.Errorf("%w: redirect URI %q must be an absolute URL", ErrInvalidClientConfig, raw)
		}
		if !isHTTPSOrLoopbackHTTP(parsed) {
			return fmt.Errorf("%w: redirect URI %q must use HTTPS except on loopback hosts", ErrInvalidClientConfig, raw)
		}
		return nil

	case AppTypeNative:
		if strings.EqualFold(rawScheme, "https") || strings.EqualFold(rawScheme, "http") {
			if parsed.Host == "" || !isHTTPSOrLoopbackHTTP(parsed) {
				return fmt.Errorf("%w: %s native redirect URI %q requires HTTPS or a loopback host", ErrInvalidClientConfig, parsed.Scheme, raw)
			}
			return nil
		}
		if !customSchemePattern.MatchString(rawScheme) {
			return fmt.Errorf("%w: native redirect URI %q has invalid custom scheme %q", ErrInvalidClientConfig, raw, rawScheme)
		}
		switch rawScheme {
		case "javascript", "data", "file", "vbscript", "about", "blob":
			return fmt.Errorf("%w: native redirect URI scheme %q is forbidden", ErrInvalidClientConfig, rawScheme)
		}
		if len(raw) <= colonIdx+1 {
			return fmt.Errorf("%w: native custom-scheme redirect URI %q is incomplete", ErrInvalidClientConfig, raw)
		}
		return nil

	default:
		return fmt.Errorf("%w: unsupported application_type %q", ErrInvalidClientConfig, applicationType)
	}
}

// SanitizeSafeImageURL trims raw and returns it when it is an absolute HTTPS (or loopback HTTP) URL without userinfo, wildcards, or fragments.
func SanitizeSafeImageURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.Contains(trimmed, "#") || strings.Contains(trimmed, "*") {
		return "", false
	}
	for i := range len(trimmed) {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "", false
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return "", false
	}
	if !isHTTPSOrLoopbackHTTP(parsed) {
		return "", false
	}
	return trimmed, true
}

// ValidateLogoURI ensures logo_uri uses HTTPS or loopback HTTP and never allows dangerous URI schemes, userinfo, or fragments.
func ValidateLogoURI(raw string) error {
	if trimmed, ok := SanitizeSafeImageURL(raw); !ok || trimmed != raw {
		return fmt.Errorf("%w: logo_uri %q must be an absolute HTTPS (or loopback HTTP) URL without userinfo, fragments, or wildcards", ErrInvalidClientConfig, raw)
	}
	return nil
}

// ClientSourceToStorage maps Proto ClientSource to canonical storage string.
func ClientSourceToStorage(value identityv1.ClientSource) (string, error) {
	switch value {
	case identityv1.ClientSource_CLIENT_SOURCE_STATIC:
		return ClientSourceStatic, nil
	case identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC:
		return ClientSourceDynamic, nil
	default:
		return "", fmt.Errorf("%w: unsupported client source %v", ErrInvalidClientConfig, value)
	}
}

// ClientSourceFromStorage maps canonical storage string to Proto ClientSource.
func ClientSourceFromStorage(value string) (identityv1.ClientSource, error) {
	switch value {
	case ClientSourceStatic:
		return identityv1.ClientSource_CLIENT_SOURCE_STATIC, nil
	case ClientSourceDynamic:
		return identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, nil
	default:
		return identityv1.ClientSource_CLIENT_SOURCE_UNSPECIFIED, fmt.Errorf("unknown stored client source %q", value)
	}
}

// ClientStatusToStorage maps Proto ClientStatus to canonical storage string.
func ClientStatusToStorage(value identityv1.ClientStatus) (string, error) {
	switch value {
	case identityv1.ClientStatus_CLIENT_STATUS_ACTIVE:
		return ClientStatusActive, nil
	case identityv1.ClientStatus_CLIENT_STATUS_DISABLED:
		return ClientStatusDisabled, nil
	default:
		return "", fmt.Errorf("%w: unsupported client status %v", ErrInvalidClientConfig, value)
	}
}

// ClientStatusFromStorage maps canonical storage string to Proto ClientStatus.
func ClientStatusFromStorage(value string) (identityv1.ClientStatus, error) {
	switch value {
	case ClientStatusActive:
		return identityv1.ClientStatus_CLIENT_STATUS_ACTIVE, nil
	case ClientStatusDisabled:
		return identityv1.ClientStatus_CLIENT_STATUS_DISABLED, nil
	default:
		return identityv1.ClientStatus_CLIENT_STATUS_UNSPECIFIED, fmt.Errorf("unknown stored client status %q", value)
	}
}

// ApplicationTypeToStorage maps Proto ApplicationType to canonical storage string.
func ApplicationTypeToStorage(value identityv1.ApplicationType) (string, error) {
	switch value {
	case identityv1.ApplicationType_APPLICATION_TYPE_WEB:
		return AppTypeWeb, nil
	case identityv1.ApplicationType_APPLICATION_TYPE_USER_AGENT:
		return AppTypeUserAgent, nil
	case identityv1.ApplicationType_APPLICATION_TYPE_NATIVE:
		return AppTypeNative, nil
	default:
		return "", fmt.Errorf("%w: unsupported application_type %v", ErrInvalidClientConfig, value)
	}
}

// ApplicationTypeFromStorage maps canonical storage string to Proto ApplicationType.
func ApplicationTypeFromStorage(value string) (identityv1.ApplicationType, error) {
	switch value {
	case AppTypeWeb:
		return identityv1.ApplicationType_APPLICATION_TYPE_WEB, nil
	case AppTypeUserAgent:
		return identityv1.ApplicationType_APPLICATION_TYPE_USER_AGENT, nil
	case AppTypeNative:
		return identityv1.ApplicationType_APPLICATION_TYPE_NATIVE, nil
	default:
		return identityv1.ApplicationType_APPLICATION_TYPE_UNSPECIFIED, fmt.Errorf("%w: unknown application_type %q", ErrInvalidClientConfig, value)
	}
}

// AuthMethodToStorage maps Proto TokenEndpointAuthMethod to canonical storage string.
func AuthMethodToStorage(value identityv1.TokenEndpointAuthMethod) (string, error) {
	switch value {
	case identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC:
		return AuthMethodBasic, nil
	case identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_POST:
		return AuthMethodPost, nil
	case identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE:
		return AuthMethodNone, nil
	default:
		return "", fmt.Errorf("%w: unsupported token_endpoint_auth_method %v", ErrInvalidClientConfig, value)
	}
}

// AuthMethodFromStorage maps canonical storage string to Proto TokenEndpointAuthMethod.
func AuthMethodFromStorage(value string) (identityv1.TokenEndpointAuthMethod, error) {
	switch value {
	case AuthMethodBasic:
		return identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC, nil
	case AuthMethodPost:
		return identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_POST, nil
	case AuthMethodNone:
		return identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE, nil
	default:
		return identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_UNSPECIFIED, fmt.Errorf("%w: unknown token_endpoint_auth_method %q", ErrInvalidClientConfig, value)
	}
}

// ClientActorTypeToStorage maps Proto ClientActorType to canonical storage string.
func ClientActorTypeToStorage(value identityv1.ClientActorType) (string, error) {
	switch value {
	case identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE:
		return string(security.ActorTypeService), nil
	case identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT:
		return string(security.ActorTypeServiceAccount), nil
	default:
		return "", fmt.Errorf("%w: unsupported actor_type %v", ErrInvalidClientConfig, value)
	}
}

// ClientActorTypeFromStorage maps canonical storage string to Proto ClientActorType.
func ClientActorTypeFromStorage(value string) (identityv1.ClientActorType, error) {
	switch security.ActorType(value) {
	case security.ActorTypeService:
		return identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE, nil
	case security.ActorTypeServiceAccount:
		return identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT, nil
	default:
		return identityv1.ClientActorType_CLIENT_ACTOR_TYPE_UNSPECIFIED, fmt.Errorf("%w: unknown actor_type %q", ErrInvalidClientConfig, value)
	}
}

func isValidSubjectID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || r == ':' || r == '#' || r == '/' {
			return false
		}
	}
	return true
}

func mergeOAuthClientUpdate(
	current *identityv1.OAuthClient,
	patch *identityv1.OAuthClient,
	mask *fieldmaskpb.FieldMask,
) *identityv1.OAuthClient {
	merged := proto.CloneOf(current)
	for _, path := range mask.GetPaths() {
		switch path {
		case identityv1.OAuthClientFields.DisplayName.String():
			merged.DisplayName = patch.DisplayName
		case identityv1.OAuthClientFields.Description.String():
			merged.Description = patch.Description
		case identityv1.OAuthClientFields.LogoUri.String():
			merged.LogoUri = patch.LogoUri
		case identityv1.OAuthClientFields.TokenEndpointAuthMethod.String():
			merged.TokenEndpointAuthMethod = patch.TokenEndpointAuthMethod
		case identityv1.OAuthClientFields.RedirectUris.String():
			merged.RedirectUris = slices.Clone(patch.GetRedirectUris())
		case identityv1.OAuthClientFields.PostLogoutRedirectUris.String():
			merged.PostLogoutRedirectUris = slices.Clone(patch.GetPostLogoutRedirectUris())
		case identityv1.OAuthClientFields.AllowedGrantTypes.String():
			merged.AllowedGrantTypes = slices.Clone(patch.GetAllowedGrantTypes())
		case identityv1.OAuthClientFields.AllowedScopes.String():
			merged.AllowedScopes = slices.Clone(patch.GetAllowedScopes())
		case identityv1.OAuthClientFields.Audiences.String():
			merged.Audiences = slices.Clone(patch.GetAudiences())
		case identityv1.OAuthClientFields.Trusted.String():
			merged.Trusted = new(patch.GetTrusted())
		}
	}
	return merged
}

func countActiveSecrets(secrets []*identityv1.OAuthClientSecret, now time.Time) int {
	count := 0
	for _, s := range secrets {
		if s.GetExpiresTime() == nil || s.GetExpiresTime().AsTime().After(now) {
			count++
		}
	}
	return count
}

func deduplicateStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
