package biz

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeOAuthClients struct {
	byID map[string]*identityv1.OAuthClient
}

func newFakeOAuthClients() *fakeOAuthClients {
	return &fakeOAuthClients{byID: make(map[string]*identityv1.OAuthClient)}
}

func (r *fakeOAuthClients) Create(_ context.Context, resource *identityv1.OAuthClient, initialSecret *identityv1.OAuthClientSecret, _ string, now time.Time) (*identityv1.OAuthClient, error) {
	if _, exists := r.byID[resource.GetClientId()]; exists {
		return nil, ErrAlreadyExists
	}
	cloned := proto.CloneOf(resource)
	cloned.Etag = "etag-1"
	cloned.CreateTime = timestamppb.New(now)
	cloned.UpdateTime = timestamppb.New(now)
	if initialSecret != nil {
		sec := proto.CloneOf(initialSecret)
		sec.CreateTime = timestamppb.New(now)
		cloned.Secrets = []*identityv1.OAuthClientSecret{sec}
	}
	r.byID[cloned.GetClientId()] = cloned
	return proto.CloneOf(cloned), nil
}

func (r *fakeOAuthClients) Get(_ context.Context, clientID string) (*identityv1.OAuthClient, error) {
	item, ok := r.byID[clientID]
	if !ok {
		return nil, ErrNotFound
	}
	return proto.CloneOf(item), nil
}

func (r *fakeOAuthClients) List(_ context.Context, query corecrud.ListQuery) (corecrud.ListResult[*identityv1.OAuthClient], error) {
	items := make([]*identityv1.OAuthClient, 0, len(r.byID))
	for _, v := range r.byID {
		items = append(items, proto.CloneOf(v))
	}
	return corecrud.NewListResult(query, items, "", nil)
}

func (r *fakeOAuthClients) Update(_ context.Context, clientID string, resource *identityv1.OAuthClient, mask *fieldmaskpb.FieldMask, expectedEtag string, now time.Time) (*identityv1.OAuthClient, error) {
	current, ok := r.byID[clientID]
	if !ok {
		return nil, ErrNotFound
	}
	if current.GetSource() == identityv1.ClientSource_CLIENT_SOURCE_STATIC {
		return nil, ErrStaticClientImmutable
	}
	if current.GetEtag() != expectedEtag {
		return nil, ErrMutationMiss
	}
	merged := mergeOAuthClientUpdate(current, resource, mask)
	if slices.Contains(mask.GetPaths(), identityv1.OAuthClientFields.AllowedResponseTypes.String()) {
		merged.AllowedResponseTypes = slices.Clone(resource.GetAllowedResponseTypes())
	}
	if merged.GetTokenEndpointAuthMethod() == identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE {
		merged.Secrets = nil
	}
	merged.Etag = "etag-updated"
	merged.UpdateTime = timestamppb.New(now)
	r.byID[clientID] = merged
	return proto.CloneOf(merged), nil
}

func (r *fakeOAuthClients) UpdateStatus(_ context.Context, clientID, expectedEtag string, status identityv1.ClientStatus, now time.Time) (*identityv1.OAuthClient, error) {
	current, ok := r.byID[clientID]
	if !ok {
		return nil, ErrNotFound
	}
	if current.GetEtag() != expectedEtag {
		return nil, ErrMutationMiss
	}
	current.Status = status
	current.Etag = "etag-status"
	current.UpdateTime = timestamppb.New(now)
	return proto.CloneOf(current), nil
}

func (r *fakeOAuthClients) Delete(_ context.Context, clientID, expectedEtag string, _ time.Time) error {
	current, ok := r.byID[clientID]
	if !ok {
		return ErrNotFound
	}
	if current.GetEtag() != expectedEtag {
		return ErrMutationMiss
	}
	delete(r.byID, clientID)
	return nil
}

func (r *fakeOAuthClients) CreateSecret(_ context.Context, clientID string, secret *identityv1.OAuthClientSecret, _ string, now time.Time) (*identityv1.OAuthClientSecret, error) {
	current, ok := r.byID[clientID]
	if !ok {
		return nil, ErrNotFound
	}
	if len(current.Secrets) >= MaxClientSecrets {
		return nil, ErrSecretLimitExceeded
	}
	sec := proto.CloneOf(secret)
	sec.CreateTime = timestamppb.New(now)
	current.Secrets = append(current.Secrets, sec)
	return proto.CloneOf(sec), nil
}

func (r *fakeOAuthClients) DeleteSecret(_ context.Context, clientID, secretID string, now time.Time) error {
	current, ok := r.byID[clientID]
	if !ok {
		return ErrNotFound
	}
	idx := -1
	targetActive := false
	active := 0
	for i, s := range current.Secrets {
		isActive := s.GetExpiresTime() == nil || s.GetExpiresTime().AsTime().After(now)
		if s.GetSecretId() == secretID {
			idx = i
			targetActive = isActive
			continue
		}
		if isActive {
			active++
		}
	}
	if idx < 0 {
		return ErrNotFound
	}
	if current.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT &&
		((targetActive && active < 1) || len(current.Secrets) <= 1) {
		return ErrLastActiveSecret
	}
	current.Secrets = slices.Delete(current.Secrets, idx, idx+1)
	return nil
}

func TestClientIDSlugAndSecretGeneration(t *testing.T) {
	for _, valid := range []string{"a", "ab", "admin", "my-web-app-01", strings.Repeat("a", 63)} {
		if !ValidateClientIDSlug(valid) {
			t.Errorf("ValidateClientIDSlug(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{"", "-abc", "abc-", "MyApp", "my_app", "app/1", strings.Repeat("a", 64)} {
		if ValidateClientIDSlug(invalid) {
			t.Errorf("ValidateClientIDSlug(%q) = true, want false", invalid)
		}
	}

	genID, err := NewGeneratedClientID()
	if err != nil || !strings.HasPrefix(genID, "cli_") || len(genID) != 28 {
		t.Fatalf("NewGeneratedClientID() = (%q, %v)", genID, err)
	}

	plain, prefix, hash, err := NewClientSecret()
	if err != nil {
		t.Fatalf("NewClientSecret() error = %v", err)
	}
	if !strings.HasPrefix(plain, "pcs_") || len(plain) < 44 || len(prefix) != 12 || !strings.HasPrefix(plain, prefix) {
		t.Fatalf("NewClientSecret() plain=%q prefix=%q", plain, prefix)
	}
	if hash != HashOpaqueSecret(plain) || hash == plain {
		t.Fatalf("NewClientSecret() hash mismatch: %q", hash)
	}
}

func TestValidateAndNormalizeOAuthClientMatrix(t *testing.T) {
	baseWeb := func() *identityv1.OAuthClient {
		return &identityv1.OAuthClient{
			DisplayName:             new(" Partner Web "),
			ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
			TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
			RedirectUris:            []string{"https://partner.example.com/cb", "https://partner.example.com/cb"},
			PostLogoutRedirectUris:  []string{"https://partner.example.com/logout"},
			AllowedGrantTypes:       []string{GrantTypeAuthorizationCode, GrantTypeRefreshToken},
			AllowedScopes:           []string{"openid", "profile", "email"},
			Trusted:                 new(false),
		}
	}

	normWeb, err := ValidateAndNormalizeOAuthClient(
		"partner-web",
		baseWeb(),
		identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC,
		identityv1.ClientStatus_CLIENT_STATUS_ACTIVE,
	)
	if err != nil {
		t.Fatalf("valid web config rejected: %v", err)
	}
	if normWeb.GetDisplayName() != "Partner Web" || len(normWeb.GetRedirectUris()) != 1 || !slices.Equal(normWeb.GetAllowedResponseTypes(), []string{"code"}) {
		t.Fatalf("normalized web = %+v", normWeb)
	}

	// SPA (user_agent) with loopback HTTP succeeds; confidential SPA fails.
	spa := &identityv1.OAuthClient{
		DisplayName:             new("SPA"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_USER_AGENT.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE.Enum(),
		RedirectUris:            []string{"http://localhost:5173/callback"},
		AllowedGrantTypes:       []string{GrantTypeAuthorizationCode},
		AllowedScopes:           []string{"openid"},
	}
	if _, err := ValidateAndNormalizeOAuthClient("spa-app", spa, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); err != nil {
		t.Fatalf("valid SPA rejected: %v", err)
	}
	spaConfidential := proto.CloneOf(spa)
	spaConfidential.TokenEndpointAuthMethod = identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_POST.Enum()
	if _, err := ValidateAndNormalizeOAuthClient("spa-app", spaConfidential, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); !errors.Is(err, ErrInvalidClientConfig) {
		t.Fatalf("confidential SPA err = %v, want ErrInvalidClientConfig", err)
	}

	// Native client accepts custom schemes & loopback HTTP, rejects dangerous schemes and client_credentials.
	native := &identityv1.OAuthClient{
		DisplayName:             new("Mobile"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_NATIVE.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE.Enum(),
		RedirectUris:            []string{"myapp://oauth/callback", "com.example.app:/oauth2redirect", "http://127.0.0.1:8080/cb"},
		AllowedGrantTypes:       []string{GrantTypeAuthorizationCode, GrantTypeRefreshToken},
		AllowedScopes:           []string{"openid", "offline_access"},
	}
	if _, err := ValidateAndNormalizeOAuthClient("mobile-app", native, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); err != nil {
		t.Fatalf("valid native config rejected: %v", err)
	}
	for _, badURI := range []string{
		"javascript:alert(1)",
		"data:text/html,hello",
		"file:///etc/passwd",
		"vbscript:msgbox(1)",
		"http://evil.example.com/cb",
		"myapp://oauth/callback#frag",
		"myapp://*/callback",
		"1invalid://callback",
		"myapp:",
	} {
		badNative := proto.CloneOf(native)
		badNative.RedirectUris = []string{badURI}
		if _, err := ValidateAndNormalizeOAuthClient("mobile-app", badNative, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); !errors.Is(err, ErrInvalidClientConfig) {
			t.Errorf("native bad URI %q accepted: err=%v", badURI, err)
		}
	}

	// M2M client_credentials validation (WEB allowed; NATIVE confidential rejected).
	m2m := &identityv1.OAuthClient{
		DisplayName:             new("Billing Worker"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_POST.Enum(),
		AllowedGrantTypes:       []string{GrantTypeClientCredentials},
		Audiences:               []string{"identity", "billing"},
	}
	normM2M, err := ValidateAndNormalizeOAuthClient("billing-worker", m2m, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE)
	if err != nil || len(normM2M.GetAllowedResponseTypes()) != 0 || normM2M.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE || normM2M.SubjectId != nil {
		t.Fatalf("valid M2M = %+v, err=%v", normM2M, err)
	}
	serviceWithSubject := proto.CloneOf(m2m)
	serviceWithSubject.SubjectId = new("sa-001")
	if _, err := ValidateAndNormalizeOAuthClient("billing-worker", serviceWithSubject, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); !errors.Is(err, ErrInvalidClientConfig) {
		t.Fatalf("service with subject_id = %v, want ErrInvalidClientConfig", err)
	}
	validSA := &identityv1.OAuthClient{
		DisplayName:             new("CI Deployer"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{GrantTypeClientCredentials},
		Audiences:               []string{"https://api.plateau.localhost"},
		ActorType:               identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
		SubjectId:               new("  01912345-6789-7abc-8def-0123456789ab  "),
	}
	normSA, err := ValidateAndNormalizeOAuthClient("sa_01912345-6789-7abc-8def-0123456789ab", validSA, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE)
	if err != nil ||
		normSA.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT ||
		normSA.GetSubjectId() != "01912345-6789-7abc-8def-0123456789ab" {
		t.Fatalf("valid service_account = %+v, err=%v", normSA, err)
	}
	for _, badSA := range []struct {
		name   string
		mutate func(*identityv1.OAuthClient)
	}{
		{name: "missing subject_id", mutate: func(c *identityv1.OAuthClient) { c.SubjectId = nil }},
		{name: "blank subject_id", mutate: func(c *identityv1.OAuthClient) { c.SubjectId = new("   ") }},
		{name: "subject_id with colon", mutate: func(c *identityv1.OAuthClient) { c.SubjectId = new("service_account:1") }},
		{name: "subject_id with slash", mutate: func(c *identityv1.OAuthClient) { c.SubjectId = new("projects/1/sa") }},
		{name: "subject_id with hash", mutate: func(c *identityv1.OAuthClient) { c.SubjectId = new("sa#admin") }},
		{name: "subject_id with space", mutate: func(c *identityv1.OAuthClient) { c.SubjectId = new("sa 1") }},
		{name: "subject_id too long", mutate: func(c *identityv1.OAuthClient) { c.SubjectId = new(strings.Repeat("a", 129)) }},
		{name: "public auth method", mutate: func(c *identityv1.OAuthClient) {
			c.TokenEndpointAuthMethod = identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE.Enum()
		}},
		{name: "authorization_code grant", mutate: func(c *identityv1.OAuthClient) {
			c.AllowedGrantTypes = []string{GrantTypeClientCredentials, GrantTypeAuthorizationCode}
			c.AllowedScopes = []string{"openid"}
		}},
		{name: "non-empty redirect_uris", mutate: func(c *identityv1.OAuthClient) {
			c.RedirectUris = []string{"https://app.example.com/cb"}
		}},
		{name: "non-empty post_logout_redirect_uris", mutate: func(c *identityv1.OAuthClient) {
			c.PostLogoutRedirectUris = []string{"https://app.example.com/logout"}
		}},
		{name: "empty audiences", mutate: func(c *identityv1.OAuthClient) {
			c.Audiences = nil
		}},
	} {
		t.Run("sa_"+badSA.name, func(t *testing.T) {
			candidate := proto.CloneOf(validSA)
			badSA.mutate(candidate)
			if _, err := ValidateAndNormalizeOAuthClient("sa_test", candidate, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); !errors.Is(err, ErrInvalidClientConfig) {
				t.Fatalf("expected ErrInvalidClientConfig, got %v", err)
			}
		})
	}
	nativeM2M := proto.CloneOf(m2m)
	nativeM2M.ApplicationType = identityv1.ApplicationType_APPLICATION_TYPE_NATIVE.Enum()
	if _, err := ValidateAndNormalizeOAuthClient("native-m2m", nativeM2M, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); !errors.Is(err, ErrInvalidClientConfig) {
		t.Fatalf("native client_credentials = %v, want ErrInvalidClientConfig", err)
	}

	invalidCases := []struct {
		name   string
		mutate func(*identityv1.OAuthClient)
	}{
		{name: "empty display_name", mutate: func(s *identityv1.OAuthClient) { s.DisplayName = new("   ") }},
		{name: "refresh without code", mutate: func(s *identityv1.OAuthClient) { s.AllowedGrantTypes = []string{GrantTypeRefreshToken} }},
		{name: "public client_credentials", mutate: func(s *identityv1.OAuthClient) {
			s.TokenEndpointAuthMethod = identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE.Enum()
			s.AllowedGrantTypes = []string{GrantTypeClientCredentials}
			s.Audiences = []string{"identity"}
		}},
		{name: "client_credentials without audiences", mutate: func(s *identityv1.OAuthClient) {
			s.AllowedGrantTypes = []string{GrantTypeClientCredentials}
			s.Audiences = nil
		}},
		{name: "code without openid scope", mutate: func(s *identityv1.OAuthClient) { s.AllowedScopes = []string{"profile"} }},
		{name: "code with unsupported scope", mutate: func(s *identityv1.OAuthClient) { s.AllowedScopes = []string{"openid", "root"} }},
		{name: "javascript logo_uri", mutate: func(s *identityv1.OAuthClient) { s.LogoUri = new("javascript:alert(1)") }},
		{name: "non-loopback http logo_uri", mutate: func(s *identityv1.OAuthClient) { s.LogoUri = new("http://cdn.example.com/logo.png") }},
		{name: "web custom scheme redirect_uri", mutate: func(s *identityv1.OAuthClient) { s.RedirectUris = []string{"myapp://cb"} }},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			spec := baseWeb()
			tc.mutate(spec)
			if _, err := ValidateAndNormalizeOAuthClient("partner-web", spec, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); !errors.Is(err, ErrInvalidClientConfig) {
				t.Fatalf("expected ErrInvalidClientConfig, got %v", err)
			}
		})
	}
}

func TestOAuthClientUsecaseLifecycleAndStaticGuard(t *testing.T) {
	repo := newFakeOAuthClients()
	uc, err := NewOAuthClientUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}
	plan := corecrud.MustBuildResourcePlan[*identityv1.OAuthClient](identityv1.OAuthClientCRUDDescriptor())

	repo.byID["admin"] = &identityv1.OAuthClient{
		Name:                    "oauthClients/admin",
		ClientId:                "admin",
		Source:                  identityv1.ClientSource_CLIENT_SOURCE_STATIC,
		Status:                  identityv1.ClientStatus_CLIENT_STATUS_ACTIVE,
		DisplayName:             new("Admin"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{GrantTypeClientCredentials},
		Audiences:               []string{"identity"},
		Etag:                    "etag-static",
	}
	staticName := identityv1.NewOAuthClientName("admin")
	updStatic, err := plan.PrepareUpdate(&identityv1.OAuthClient{
		Name:        "oauthClients/admin",
		DisplayName: new("Hacked"),
		Etag:        "etag-static",
	}, &fieldmaskpb.FieldMask{Paths: []string{"display_name"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.UpdateOAuthClient(t.Context(), staticName, updStatic); !errors.Is(err, ErrStaticClientImmutable) {
		t.Fatalf("Update static = %v, want ErrStaticClientImmutable", err)
	}
	if _, err := uc.DisableOAuthClient(t.Context(), staticName, "etag-static"); !errors.Is(err, ErrStaticClientImmutable) {
		t.Fatalf("Disable static = %v, want ErrStaticClientImmutable", err)
	}
	if _, err := uc.EnableOAuthClient(t.Context(), staticName, "etag-static"); !errors.Is(err, ErrStaticClientImmutable) {
		t.Fatalf("Enable static = %v, want ErrStaticClientImmutable", err)
	}
	if err := uc.DeleteOAuthClient(t.Context(), staticName, "etag-static"); !errors.Is(err, ErrStaticClientImmutable) {
		t.Fatalf("Delete static = %v, want ErrStaticClientImmutable", err)
	}
	if _, _, err := uc.CreateOAuthClientSecret(t.Context(), staticName, "rot", nil); !errors.Is(err, ErrStaticClientImmutable) {
		t.Fatalf("CreateSecret static = %v, want ErrStaticClientImmutable", err)
	}
	if err := uc.DeleteOAuthClientSecret(t.Context(), staticName, "sec-1"); !errors.Is(err, ErrStaticClientImmutable) {
		t.Fatalf("DeleteSecret static = %v, want ErrStaticClientImmutable", err)
	}

	prepCreate, err := plan.PrepareCreate(&identityv1.OAuthClient{
		DisplayName:             new("Dynamic Web"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		RedirectUris:            []string{"https://app.example.com/cb"},
		AllowedGrantTypes:       []string{GrantTypeAuthorizationCode, GrantTypeRefreshToken},
		AllowedScopes:           []string{"openid", "email"},
	})
	if err != nil {
		t.Fatal(err)
	}
	created, initialPlain, err := uc.RegisterOAuthClient(t.Context(), "dyn-web", prepCreate, "", false)
	if err != nil || !strings.HasPrefix(initialPlain, "pcs_") || len(created.GetSecrets()) != 1 || created.GetSecrets()[0].GetName() != DefaultSecretName {
		t.Fatalf("RegisterOAuthClient() = (%+v, %q, %v)", created, initialPlain, err)
	}
	dynName := identityv1.NewOAuthClientName("dyn-web")

	if _, err := uc.EnableOAuthClient(t.Context(), dynName, created.GetEtag()); !errors.Is(err, ErrClientInvalidState) {
		t.Fatalf("Enable active client = %v, want ErrClientInvalidState", err)
	}

	past := time.Now().UTC().Add(-time.Minute)
	if _, _, err := uc.CreateOAuthClientSecret(t.Context(), dynName, "expired", &past); !errors.Is(err, ErrInvalidClientConfig) {
		t.Fatalf("CreateSecret(past) = %v, want ErrInvalidClientConfig", err)
	}
	for i := 2; i <= MaxClientSecrets; i++ {
		if _, plain, err := uc.CreateOAuthClientSecret(t.Context(), dynName, "key", nil); err != nil || !strings.HasPrefix(plain, "pcs_") {
			t.Fatalf("CreateSecret #%d err = %v", i, err)
		}
	}
	if _, _, err := uc.CreateOAuthClientSecret(t.Context(), dynName, "key-6", nil); !errors.Is(err, ErrSecretLimitExceeded) {
		t.Fatalf("CreateSecret #6 = %v, want ErrSecretLimitExceeded", err)
	}

	prepPublic, err := plan.PrepareCreate(&identityv1.OAuthClient{
		DisplayName:             new("Public Native"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_NATIVE.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE.Enum(),
		RedirectUris:            []string{"myapp://callback"},
		AllowedGrantTypes:       []string{GrantTypeAuthorizationCode},
		AllowedScopes:           []string{"openid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	pubClient, pubSecret, err := uc.RegisterOAuthClient(t.Context(), "", prepPublic, "", false)
	if err != nil || pubSecret != "" || !strings.HasPrefix(pubClient.GetClientId(), "cli_") {
		t.Fatalf("Register public client = (%+v, %q, %v)", pubClient, pubSecret, err)
	}
	switchToBasic, err := plan.PrepareUpdate(&identityv1.OAuthClient{
		Name:                    pubClient.GetName(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		Etag:                    pubClient.GetEtag(),
	}, &fieldmaskpb.FieldMask{Paths: []string{"token_endpoint_auth_method"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.UpdateOAuthClient(t.Context(), identityv1.NewOAuthClientName(pubClient.GetClientId()), switchToBasic); !errors.Is(err, ErrInvalidClientConfig) {
		t.Fatalf("Switch NONE->BASIC with 0 secrets = %v, want ErrInvalidClientConfig", err)
	}

	// ServiceAccount lifecycle: skip_initial_secret=true (0 initial secrets), 0-secret metadata update, and deleting last secret down to 0.
	const saID = "01912345-6789-7abc-8def-0123456789ab"
	prepSA, err := plan.PrepareCreate(&identityv1.OAuthClient{
		DisplayName:             new("Project Deployer"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{GrantTypeClientCredentials},
		Audiences:               []string{"https://api.plateau.localhost"},
		ActorType:               identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
		SubjectId:               new(saID),
	})
	if err != nil {
		t.Fatal(err)
	}
	saClient, saInitialSecret, err := uc.RegisterOAuthClient(t.Context(), "sa_"+saID, prepSA, "", true)
	if err != nil || saInitialSecret != "" || len(saClient.GetSecrets()) != 0 || saClient.GetClientId() != "sa_"+saID || saClient.GetSubjectId() != saID {
		t.Fatalf("RegisterOAuthClient(SA, skipInitialSecret) = (%+v, %q, %v)", saClient, saInitialSecret, err)
	}
	saName := identityv1.NewOAuthClientName(saClient.GetClientId())

	// Updating SA display_name while holding 0 secrets succeeds.
	updSA, err := plan.PrepareUpdate(&identityv1.OAuthClient{
		Name:        saClient.GetName(),
		DisplayName: new("Project Deployer Renamed"),
		Etag:        saClient.GetEtag(),
	}, &fieldmaskpb.FieldMask{Paths: []string{"display_name"}})
	if err != nil {
		t.Fatal(err)
	}
	saUpdated, err := uc.UpdateOAuthClient(t.Context(), saName, updSA)
	if err != nil || saUpdated.GetDisplayName() != "Project Deployer Renamed" {
		t.Fatalf("UpdateOAuthClient(SA with 0 secrets) = (%+v, %v)", saUpdated, err)
	}

	// Issue 2 keys for SA and delete both down to 0 active secrets.
	saKey1, _, err := uc.CreateOAuthClientSecret(t.Context(), saName, "Key 1", nil)
	if err != nil {
		t.Fatal(err)
	}
	saKey2, _, err := uc.CreateOAuthClientSecret(t.Context(), saName, "Key 2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := uc.DeleteOAuthClientSecret(t.Context(), saName, saKey1.GetSecretId()); err != nil {
		t.Fatalf("DeleteOAuthClientSecret(SA key 1) = %v", err)
	}
	if err := uc.DeleteOAuthClientSecret(t.Context(), saName, saKey2.GetSecretId()); err != nil {
		t.Fatalf("DeleteOAuthClientSecret(SA last key -> 0) = %v", err)
	}
	saAfterZero, err := uc.GetOAuthClient(t.Context(), saName)
	if err != nil || len(saAfterZero.GetSecrets()) != 0 {
		t.Fatalf("GetOAuthClient(SA after deleting all keys) = (%+v, %v)", saAfterZero, err)
	}

	// Regular SERVICE confidential client still blocks deleting its last secret.
	prepSvc, err := plan.PrepareCreate(&identityv1.OAuthClient{
		DisplayName:             new("Regular Service"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{GrantTypeClientCredentials},
		Audiences:               []string{"identity"},
	})
	if err != nil {
		t.Fatal(err)
	}
	svcClient, _, err := uc.RegisterOAuthClient(t.Context(), "reg-svc", prepSvc, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := uc.DeleteOAuthClientSecret(t.Context(), identityv1.NewOAuthClientName("reg-svc"), svcClient.GetSecrets()[0].GetSecretId()); !errors.Is(err, ErrLastActiveSecret) {
		t.Fatalf("DeleteOAuthClientSecret(regular SERVICE last key) = %v, want ErrLastActiveSecret", err)
	}
}

func TestConsentAndAuthorizedAppsUsecase(t *testing.T) {
	u := activeUser()
	users := &fakeAccountUsers{user: u}
	creds := new(fakeCredentials)
	sessions := new(fakeSessions)
	sessionUC := newSessionForTest(t, users, sessions)
	const ownerTok = "consent-owner-token-1"
	consents := &fakeConsents{
		pending: &fakeConsentPending{
			view: &identityv1.ConsentView{
				RequestId:       "req-consent-1",
				ClientId:        "third-party",
				ClientName:      "Third Party App",
				LogoUri:         "https://third.example.com/logo.png",
				RequestedScopes: []string{"openid", "email", "profile"},
			},
			ownerHash:   HashOpaqueSecret(ownerTok),
			redirectURI: "https://third.example.com/callback",
			state:       "st-99",
		},
		granted: map[string][]string{"user-1:third-party": {"openid"}},
		apps: []*identityv1.AuthorizedApp{
			{ClientId: "third-party", ClientName: "Third Party App", GrantedScopes: []string{"openid"}},
		},
	}
	authnUC, err := NewAuthenticationUsecase(&identityconf.Identity{}, &identityconf.OIDC{Issuer: new("https://id.example.com")}, users, creds, sessionUC, newFakeAuthFlows(users, creds, sessions), consents, newFakeIdpRepo(), new(fakeFederationRepo))
	if err != nil {
		t.Fatal(err)
	}

	// Wrong browser owner token rejected.
	if _, err := authnUC.GetConsentView(t.Context(), u, "wrong-owner", "req-consent-1"); !errors.Is(err, ErrOIDCRequestInvalid) {
		t.Fatalf("GetConsentView(wrong owner) = %v, want ErrOIDCRequestInvalid", err)
	}

	view, err := authnUC.GetConsentView(t.Context(), u, ownerTok, "req-consent-1")
	if err != nil || view.GetClientName() != "Third Party App" || view.GetUserEmail() != u.GetEmail() || !slices.Equal(view.GetGrantedScopes(), []string{"openid"}) {
		t.Fatalf("GetConsentView() = (%+v, %v)", view, err)
	}

	approveURI, approveCID, err := authnUC.SubmitConsentDecision(t.Context(), u, ownerTok, "req-consent-1", true)
	if err != nil || approveCID != "third-party" || approveURI != "/authorize/callback?id=req-consent-1" {
		t.Fatalf("SubmitConsentDecision(approve) = (%q, %q, %v)", approveURI, approveCID, err)
	}
	if !slices.Equal(consents.granted["user-1:third-party"], []string{"email", "openid", "profile"}) {
		t.Fatalf("merged scopes = %v", consents.granted["user-1:third-party"])
	}

	denyURI, denyCID, err := authnUC.SubmitConsentDecision(t.Context(), u, ownerTok, "req-consent-1", false)
	if err != nil || denyCID != "third-party" {
		t.Fatalf("SubmitConsentDecision(deny) = (%q, %q, %v)", denyURI, denyCID, err)
	}
	parsedDeny, err := url.Parse(denyURI)
	if err != nil || parsedDeny.Query().Get("error") != "access_denied" || parsedDeny.Query().Get("state") != "st-99" || parsedDeny.Query().Get("iss") != "https://id.example.com" {
		t.Fatalf("deny redirect = %q", denyURI)
	}

	accUC, err := NewAccountUsecase(&identityconf.Identity{}, users, creds, new(fakeVerificationTokens), new(fakePasswordResetTokens), consents, new(fakeFederationRepo), &fakeCAP{valid: true}, new(fakeMailSender), accountTestRuntime())
	if err != nil {
		t.Fatal(err)
	}
	apps, err := accUC.ListAuthorizedApps(t.Context(), "user-1")
	if err != nil || len(apps) != 1 || apps[0].GetClientId() != "third-party" {
		t.Fatalf("ListAuthorizedApps() = (%+v, %v)", apps, err)
	}
	if err := accUC.RevokeAuthorizedApp(t.Context(), "user-1", "third-party"); err != nil || !slices.Equal(consents.revoked, []string{"third-party"}) {
		t.Fatalf("RevokeAuthorizedApp() err=%v revoked=%v", err, consents.revoked)
	}
}
