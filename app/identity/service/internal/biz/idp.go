package biz

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

const (
	idpGeneratedAlphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	idpGeneratedLen      = 16
)

var (
	defaultOIDCIdpScopes   = []string{"openid", "profile", "email"}
	defaultGitHubIdpScopes = []string{"read:user", "user:email"}
)

// IdentityProviderSecretRecord pairs a projected IdentityProvider Proto with its stored AES-256-GCM ciphertext.
type IdentityProviderSecretRecord struct {
	Provider               *identityv1.IdentityProvider
	ClientSecretCiphertext []byte
}

// ActiveIdentityProviderRuntime holds the decrypted runtime configuration of an active connector.
type ActiveIdentityProviderRuntime struct {
	Provider     *identityv1.IdentityProvider
	ClientSecret string
}

// IdentityProviderRepo is the persistence port for dynamic external identity providers.
type IdentityProviderRepo interface {
	Create(ctx context.Context, resource *identityv1.IdentityProvider, secretCiphertext []byte, secretPrefix string, now time.Time) (*identityv1.IdentityProvider, error)
	Get(ctx context.Context, idpID string) (*identityv1.IdentityProvider, error)
	GetWithCiphertext(ctx context.Context, idpID string) (*IdentityProviderSecretRecord, error)
	List(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*identityv1.IdentityProvider], error)
	ListPublicActive(ctx context.Context) ([]*identityv1.ExternalIdentityProvider, error)
	Update(ctx context.Context, idpID string, resource *identityv1.IdentityProvider, mask *fieldmaskpb.FieldMask, secretCiphertext []byte, secretPrefix, expectedEtag string, now time.Time) (*identityv1.IdentityProvider, error)
	UpdateStatus(ctx context.Context, idpID, expectedEtag string, status identityv1.IdentityProviderStatus, now time.Time) (*identityv1.IdentityProvider, error)
	Delete(ctx context.Context, idpID, expectedEtag string, now time.Time) error
}

// IdentityProviderUsecase owns dynamic external identity provider CRUD, secret encryption, and runtime resolution.
type IdentityProviderUsecase struct {
	providers      IdentityProviderRepo
	cipher         *SecretAEAD
	externalOrigin string
}

// NewIdentityProviderUsecase constructs the dynamic external identity provider management usecase.
func NewIdentityProviderUsecase(
	providers IdentityProviderRepo,
	cipher *SecretAEAD,
	app *bootstrapv1.App,
) (*IdentityProviderUsecase, error) {
	if providers == nil || cipher == nil {
		return nil, fmt.Errorf("identity provider: dependency is nil")
	}
	externalOrigin := strings.TrimRight(strings.TrimSpace(app.GetExternalUrl()), "/")
	if externalOrigin == "" {
		return nil, fmt.Errorf("identity provider: external_url is empty")
	}
	return &IdentityProviderUsecase{
		providers:      providers,
		cipher:         cipher,
		externalOrigin: externalOrigin,
	}, nil
}

// BuildIdpCallbackURL formats the read-only callback URL for an external identity provider.
func BuildIdpCallbackURL(externalOrigin, idpID string) string {
	return strings.TrimRight(strings.TrimSpace(externalOrigin), "/") + "/v1/identity/authn/idp/" + idpID + "/callback"
}

// NewGeneratedIdpID generates a random lowercase alphanumeric identifier prefixed with "idp_".
func NewGeneratedIdpID() (string, error) {
	const maxUnbiased = 252 // 36 * 7
	var out [idpGeneratedLen]byte
	var buf [32]byte
	filled := 0
	for filled < idpGeneratedLen {
		if _, err := rand.Read(buf[:]); err != nil {
			return "", fmt.Errorf("generate identity provider ID: %w", err)
		}
		for _, b := range buf {
			if b < maxUnbiased {
				out[filled] = idpGeneratedAlphabet[int(b)%len(idpGeneratedAlphabet)]
				filled++
				if filled == idpGeneratedLen {
					break
				}
			}
		}
	}
	return "idp_" + string(out[:]), nil
}

// ValidateIdpID reports whether id is a valid custom slug or an auto-generated "idp_" identifier.
func ValidateIdpID(id string) bool {
	if ValidateSlugID(id) {
		return true
	}
	const prefix = "idp_"
	if len(id) != len(prefix)+idpGeneratedLen || !strings.HasPrefix(id, prefix) {
		return false
	}
	for i := len(prefix); i < len(id); i++ {
		ch := id[i]
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
			return false
		}
	}
	return true
}

// CreateIdentityProvider validates, encrypts client_secret, and persists a dynamic external identity provider.
func (uc *IdentityProviderUsecase) CreateIdentityProvider(
	ctx context.Context,
	customIdpID string,
	prepared corecrud.PreparedCreate[*identityv1.IdentityProvider],
) (*identityv1.IdentityProvider, error) {
	now := time.Now().UTC()

	idpID := customIdpID
	if idpID != "" {
		if !ValidateSlugID(idpID) {
			return nil, fmt.Errorf("%w: identity_provider_id %q must be 1-63 lowercase alphanumeric or hyphen characters", ErrInvalidIdpConfig, idpID)
		}
	} else {
		generated, err := NewGeneratedIdpID()
		if err != nil {
			return nil, err
		}
		idpID = generated
	}

	input := prepared.Resource()
	rawSecret := input.GetClientSecret()
	if strings.TrimSpace(rawSecret) == "" {
		return nil, fmt.Errorf("%w: client_secret is required", ErrInvalidIdpConfig)
	}

	toCreate, err := ValidateAndNormalizeIdentityProvider(
		idpID,
		input,
		identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE,
		uc.externalOrigin,
	)
	if err != nil {
		return nil, err
	}

	ciphertext, err := uc.cipher.Encrypt(idpID, rawSecret)
	if err != nil {
		return nil, fmt.Errorf("encrypt client_secret: %w", err)
	}
	prefix := MaskClientSecretPrefix(rawSecret)

	return uc.providers.Create(ctx, toCreate, ciphertext, prefix, now)
}

// GetIdentityProvider returns one configured external identity provider by canonical resource name.
func (uc *IdentityProviderUsecase) GetIdentityProvider(
	ctx context.Context,
	name identityv1.IdentityProviderName,
) (*identityv1.IdentityProvider, error) {
	return uc.providers.Get(ctx, name.IdentityProvider)
}

// ListIdentityProviders lists configured external identity providers.
func (uc *IdentityProviderUsecase) ListIdentityProviders(
	ctx context.Context,
	query corecrud.ListQuery,
) (corecrud.ListResult[*identityv1.IdentityProvider], error) {
	return uc.providers.List(ctx, query)
}

// UpdateIdentityProvider updates mutable configuration and optionally rotates client_secret when included in writeMask.
func (uc *IdentityProviderUsecase) UpdateIdentityProvider(
	ctx context.Context,
	name identityv1.IdentityProviderName,
	prepared corecrud.PreparedUpdate[*identityv1.IdentityProvider],
) (*identityv1.IdentityProvider, error) {
	now := time.Now().UTC()
	current, err := uc.providers.Get(ctx, name.IdentityProvider)
	if err != nil {
		return nil, err
	}
	expectedEtag := prepared.Etag()
	if expectedEtag == "" || expectedEtag != current.GetEtag() {
		return nil, ErrIdpEtagMismatch
	}
	if err := prepared.ValidateImmutable(current); err != nil {
		return nil, err
	}

	writeMask := prepared.WriteMask()
	merged := mergeIdentityProviderUpdate(current, prepared.Resource(), writeMask)
	normalized, err := ValidateAndNormalizeIdentityProvider(
		current.GetIdpId(),
		merged,
		current.GetStatus(),
		uc.externalOrigin,
	)
	if err != nil {
		return nil, err
	}

	var (
		ciphertext []byte
		prefix     string
	)
	if prepared.Has(identityv1.IdentityProviderUpdateFields.ClientSecret) {
		rawSecret := prepared.Resource().GetClientSecret()
		if strings.TrimSpace(rawSecret) == "" {
			return nil, fmt.Errorf("%w: client_secret must not be empty when masked", ErrInvalidIdpConfig)
		}
		ciphertext, err = uc.cipher.Encrypt(current.GetIdpId(), rawSecret)
		if err != nil {
			return nil, fmt.Errorf("encrypt updated client_secret: %w", err)
		}
		prefix = MaskClientSecretPrefix(rawSecret)
	}

	updated, err := uc.providers.Update(ctx, name.IdentityProvider, normalized, proto.CloneOf(writeMask), ciphertext, prefix, expectedEtag, now)
	if errors.Is(err, ErrMutationMiss) {
		return nil, ErrIdpEtagMismatch
	}
	return updated, err
}

// DisableIdentityProvider disables an active identity provider and invalidates pending link flows.
func (uc *IdentityProviderUsecase) DisableIdentityProvider(
	ctx context.Context,
	name identityv1.IdentityProviderName,
	expectedEtag string,
) (*identityv1.IdentityProvider, error) {
	return uc.updateStatus(ctx, name, expectedEtag, identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED)
}

// EnableIdentityProvider re-enables a disabled identity provider.
func (uc *IdentityProviderUsecase) EnableIdentityProvider(
	ctx context.Context,
	name identityv1.IdentityProviderName,
	expectedEtag string,
) (*identityv1.IdentityProvider, error) {
	return uc.updateStatus(ctx, name, expectedEtag, identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE)
}

func (uc *IdentityProviderUsecase) updateStatus(
	ctx context.Context,
	name identityv1.IdentityProviderName,
	expectedEtag string,
	status identityv1.IdentityProviderStatus,
) (*identityv1.IdentityProvider, error) {
	now := time.Now().UTC()
	current, err := uc.providers.Get(ctx, name.IdentityProvider)
	if err != nil {
		return nil, err
	}
	if status == identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE &&
		current.GetStatus() != identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED {
		return nil, ErrIdpInvalidState
	}
	if expectedEtag != "" && expectedEtag != current.GetEtag() {
		return nil, ErrIdpEtagMismatch
	}
	updated, err := uc.providers.UpdateStatus(ctx, name.IdentityProvider, current.GetEtag(), status, now)
	if errors.Is(err, ErrMutationMiss) {
		return nil, ErrIdpEtagMismatch
	}
	return updated, err
}

// DeleteIdentityProvider permanently deletes an identity provider, cascading federated links and pending flows.
func (uc *IdentityProviderUsecase) DeleteIdentityProvider(
	ctx context.Context,
	name identityv1.IdentityProviderName,
	expectedEtag string,
) error {
	now := time.Now().UTC()
	current, err := uc.providers.Get(ctx, name.IdentityProvider)
	if err != nil {
		return err
	}
	if expectedEtag != "" && expectedEtag != current.GetEtag() {
		return ErrIdpEtagMismatch
	}
	err = uc.providers.Delete(ctx, name.IdentityProvider, current.GetEtag(), now)
	if errors.Is(err, ErrMutationMiss) {
		return ErrIdpEtagMismatch
	}
	return err
}

// ResolveActiveRuntime loads an active identity provider and decrypts its client_secret for protocol runtime execution.
func (uc *IdentityProviderUsecase) ResolveActiveRuntime(
	ctx context.Context,
	idpID string,
) (*ActiveIdentityProviderRuntime, error) {
	if strings.TrimSpace(idpID) == "" {
		return nil, ErrIdpUnavailable
	}
	record, err := uc.providers.GetWithCiphertext(ctx, idpID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrIdpUnavailable
		}
		return nil, fmt.Errorf("get identity provider runtime: %w", err)
	}
	if record.Provider.GetStatus() != identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE {
		return nil, ErrIdpUnavailable
	}
	secret, err := uc.cipher.Decrypt(idpID, record.ClientSecretCiphertext)
	if err != nil {
		return nil, fmt.Errorf("decrypt identity provider secret: %w", err)
	}
	return &ActiveIdentityProviderRuntime{
		Provider:     record.Provider,
		ClientSecret: secret,
	}, nil
}

// ValidateAndNormalizeIdentityProvider validates and normalizes an IdentityProvider protobuf message into a canonical instance.
func ValidateAndNormalizeIdentityProvider(
	idpID string,
	input *identityv1.IdentityProvider,
	status identityv1.IdentityProviderStatus,
	externalOrigin string,
) (*identityv1.IdentityProvider, error) {
	trimmedID := strings.TrimSpace(idpID)
	if trimmedID == "" || trimmedID != idpID || !ValidateIdpID(trimmedID) {
		return nil, fmt.Errorf("%w: idp_id %q is invalid", ErrInvalidIdpConfig, idpID)
	}
	template := input.GetTemplate()
	if _, err := IdpTemplateToStorage(template); err != nil {
		return nil, err
	}

	displayName := strings.TrimSpace(input.GetDisplayName())
	if displayName == "" {
		return nil, fmt.Errorf("%w: display_name is required", ErrInvalidIdpConfig)
	}

	var description *string
	if trimmed := strings.TrimSpace(input.GetDescription()); trimmed != "" {
		description = &trimmed
	}

	var logoURI *string
	if rawLogo := strings.TrimSpace(input.GetLogoUri()); rawLogo != "" {
		safeLogo, ok := SanitizeSafeImageURL(rawLogo)
		if !ok {
			return nil, fmt.Errorf("%w: logo_uri %q must use HTTPS (or loopback HTTP) without userinfo, fragments, or wildcards", ErrInvalidIdpConfig, rawLogo)
		}
		logoURI = &safeLogo
	}

	clientID := strings.TrimSpace(input.GetClientId())
	if clientID == "" {
		return nil, fmt.Errorf("%w: client_id is required", ErrInvalidIdpConfig)
	}

	for _, scope := range input.GetScopes() {
		if scope == "" || strings.TrimSpace(scope) != scope {
			return nil, fmt.Errorf("%w: scope is empty or contains surrounding whitespace", ErrInvalidIdpConfig)
		}
	}
	scopes := deduplicateStrings(input.GetScopes())

	var issuer *string
	switch template {
	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC:
		normIssuer, err := NormalizeExternalOIDCIssuer(input.GetIssuer())
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidIdpConfig, err)
		}
		issuer = &normIssuer
		if len(scopes) == 0 {
			scopes = slices.Clone(defaultOIDCIdpScopes)
		} else if !slices.Contains(scopes, "openid") {
			scopes = append([]string{"openid"}, scopes...)
		}

	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE:
		googleIssuer := GoogleOIDCIssuer
		issuer = &googleIssuer
		if len(scopes) == 0 {
			scopes = slices.Clone(defaultOIDCIdpScopes)
		} else if !slices.Contains(scopes, "openid") {
			scopes = append([]string{"openid"}, scopes...)
		}

	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB:
		issuer = nil
		if len(scopes) == 0 {
			scopes = slices.Clone(defaultGitHubIdpScopes)
		}
	}

	allowAutoSignup := true
	if input.AllowAutoSignup != nil {
		allowAutoSignup = input.GetAllowAutoSignup()
	}

	linkingPolicy := input.GetEmailLinkingPolicy()
	if linkingPolicy == identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_UNSPECIFIED {
		linkingPolicy = identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD
	}
	if _, err := EmailLinkingPolicyToStorage(linkingPolicy); err != nil {
		return nil, err
	}

	return &identityv1.IdentityProvider{
		Name:               identityv1.NewIdentityProviderName(trimmedID).MustFormat(),
		IdpId:              trimmedID,
		Template:           &template,
		Status:             status,
		DisplayName:        &displayName,
		Description:        description,
		LogoUri:            logoURI,
		Issuer:             issuer,
		ClientId:           &clientID,
		HasClientSecret:    true,
		Scopes:             scopes,
		AllowAutoSignup:    &allowAutoSignup,
		EmailLinkingPolicy: &linkingPolicy,
		CallbackUrl:        BuildIdpCallbackURL(externalOrigin, trimmedID),
	}, nil
}

func mergeIdentityProviderUpdate(
	current *identityv1.IdentityProvider,
	patch *identityv1.IdentityProvider,
	mask *fieldmaskpb.FieldMask,
) *identityv1.IdentityProvider {
	merged := proto.CloneOf(current)
	for _, path := range mask.GetPaths() {
		switch path {
		case identityv1.IdentityProviderFields.DisplayName.String():
			merged.DisplayName = patch.DisplayName
		case identityv1.IdentityProviderFields.Description.String():
			merged.Description = patch.Description
		case identityv1.IdentityProviderFields.LogoUri.String():
			merged.LogoUri = patch.LogoUri
		case identityv1.IdentityProviderFields.Issuer.String():
			merged.Issuer = patch.Issuer
		case identityv1.IdentityProviderFields.ClientId.String():
			merged.ClientId = patch.ClientId
		case identityv1.IdentityProviderFields.Scopes.String():
			merged.Scopes = slices.Clone(patch.GetScopes())
		case identityv1.IdentityProviderFields.AllowAutoSignup.String():
			merged.AllowAutoSignup = patch.AllowAutoSignup
		case identityv1.IdentityProviderFields.EmailLinkingPolicy.String():
			merged.EmailLinkingPolicy = patch.EmailLinkingPolicy
		}
	}
	return merged
}

// IdpTemplateToStorage maps Proto IdentityProviderTemplate to canonical storage string.
func IdpTemplateToStorage(value identityv1.IdentityProviderTemplate) (string, error) {
	switch value {
	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC:
		return IdpTemplateGenericOIDC, nil
	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE:
		return IdpTemplateGoogle, nil
	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB:
		return IdpTemplateGitHub, nil
	default:
		return "", fmt.Errorf("%w: unsupported identity provider template %v", ErrInvalidIdpConfig, value)
	}
}

// IdpTemplateFromStorage maps canonical storage string to Proto IdentityProviderTemplate.
func IdpTemplateFromStorage(value string) (identityv1.IdentityProviderTemplate, error) {
	switch value {
	case IdpTemplateGenericOIDC:
		return identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC, nil
	case IdpTemplateGoogle:
		return identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE, nil
	case IdpTemplateGitHub:
		return identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB, nil
	default:
		return identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_UNSPECIFIED, fmt.Errorf("unknown stored identity provider template %q", value)
	}
}

// IdpStatusToStorage maps Proto IdentityProviderStatus to canonical storage string.
func IdpStatusToStorage(value identityv1.IdentityProviderStatus) (string, error) {
	switch value {
	case identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE:
		return IdpStatusActive, nil
	case identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED:
		return IdpStatusDisabled, nil
	default:
		return "", fmt.Errorf("%w: unsupported identity provider status %v", ErrInvalidIdpConfig, value)
	}
}

// IdpStatusFromStorage maps canonical storage string to Proto IdentityProviderStatus.
func IdpStatusFromStorage(value string) (identityv1.IdentityProviderStatus, error) {
	switch value {
	case IdpStatusActive:
		return identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE, nil
	case IdpStatusDisabled:
		return identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED, nil
	default:
		return identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_UNSPECIFIED, fmt.Errorf("unknown stored identity provider status %q", value)
	}
}

// EmailLinkingPolicyToStorage maps Proto EmailLinkingPolicy to canonical storage string.
func EmailLinkingPolicyToStorage(value identityv1.EmailLinkingPolicy) (string, error) {
	switch value {
	case identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD:
		return EmailLinkingPromptPassword, nil
	case identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL:
		return EmailLinkingAutoLinkVerified, nil
	default:
		return "", fmt.Errorf("%w: unsupported email_linking_policy %v", ErrInvalidIdpConfig, value)
	}
}

// EmailLinkingPolicyFromStorage maps canonical storage string to Proto EmailLinkingPolicy.
func EmailLinkingPolicyFromStorage(value string) (identityv1.EmailLinkingPolicy, error) {
	switch value {
	case EmailLinkingPromptPassword:
		return identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD, nil
	case EmailLinkingAutoLinkVerified:
		return identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL, nil
	default:
		return identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_UNSPECIFIED, fmt.Errorf("unknown stored email_linking_policy %q", value)
	}
}
