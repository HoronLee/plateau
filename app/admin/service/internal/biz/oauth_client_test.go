package biz

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubIdentityOAuthClientRepo struct {
	identityv1.OAuthClientServiceClient
	calls         int
	lastRegister  *identityv1.RegisterOAuthClientRequest
	lastGet       *identityv1.GetOAuthClientRequest
	lastList      *identityv1.ListOAuthClientsRequest
	lastUpdate    *identityv1.UpdateOAuthClientRequest
	lastDisable   *identityv1.DisableOAuthClientRequest
	lastEnable    *identityv1.EnableOAuthClientRequest
	lastDelete    *identityv1.DeleteOAuthClientRequest
	lastCreateSec *identityv1.CreateOAuthClientSecretRequest
	lastDeleteSec *identityv1.DeleteOAuthClientSecretRequest
	registerResp  *identityv1.RegisterOAuthClientResponse
	getResp       *identityv1.OAuthClient
	listResp      *identityv1.ListOAuthClientsResponse
	updateResp    *identityv1.OAuthClient
	disableResp   *identityv1.OAuthClient
	enableResp    *identityv1.OAuthClient
	createSecResp *identityv1.CreateOAuthClientSecretResponse
	downstreamErr error
}

func (s *stubIdentityOAuthClientRepo) RegisterOAuthClient(_ context.Context, req *identityv1.RegisterOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.RegisterOAuthClientResponse, error) {
	s.calls++
	s.lastRegister = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.registerResp, nil
}

func (s *stubIdentityOAuthClientRepo) GetOAuthClient(_ context.Context, req *identityv1.GetOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	s.calls++
	s.lastGet = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.getResp, nil
}

func (s *stubIdentityOAuthClientRepo) ListOAuthClients(_ context.Context, req *identityv1.ListOAuthClientsRequest, _ ...grpc.CallOption) (*identityv1.ListOAuthClientsResponse, error) {
	s.calls++
	s.lastList = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.listResp, nil
}

func (s *stubIdentityOAuthClientRepo) UpdateOAuthClient(_ context.Context, req *identityv1.UpdateOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	s.calls++
	s.lastUpdate = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.updateResp, nil
}

func (s *stubIdentityOAuthClientRepo) DisableOAuthClient(_ context.Context, req *identityv1.DisableOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	s.calls++
	s.lastDisable = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.disableResp, nil
}

func (s *stubIdentityOAuthClientRepo) EnableOAuthClient(_ context.Context, req *identityv1.EnableOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	s.calls++
	s.lastEnable = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.enableResp, nil
}

func (s *stubIdentityOAuthClientRepo) DeleteOAuthClient(_ context.Context, req *identityv1.DeleteOAuthClientRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	s.calls++
	s.lastDelete = req
	return &emptypb.Empty{}, s.downstreamErr
}

func (s *stubIdentityOAuthClientRepo) CreateOAuthClientSecret(_ context.Context, req *identityv1.CreateOAuthClientSecretRequest, _ ...grpc.CallOption) (*identityv1.CreateOAuthClientSecretResponse, error) {
	s.calls++
	s.lastCreateSec = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.createSecResp, nil
}

func (s *stubIdentityOAuthClientRepo) DeleteOAuthClientSecret(_ context.Context, req *identityv1.DeleteOAuthClientSecretRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	s.calls++
	s.lastDeleteSec = req
	return &emptypb.Empty{}, s.downstreamErr
}

func TestOAuthClientUsecaseOrchestrationAndGuards(t *testing.T) {
	if _, err := NewOAuthClientUsecase(nil); err == nil {
		t.Fatal("NewOAuthClientUsecase(nil) succeeded, want error")
	}

	total := int64(2)
	expires := timestamppb.New(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC))
	repo := &stubIdentityOAuthClientRepo{
		listResp: &identityv1.ListOAuthClientsResponse{
			Clients:       []*identityv1.OAuthClient{{Name: "oauthClients/admin", ClientId: "admin"}},
			NextPageToken: "cursor-2",
			TotalSize:     &total,
		},
		getResp: &identityv1.OAuthClient{Name: "oauthClients/blog-web", ClientId: "blog-web"},
		registerResp: &identityv1.RegisterOAuthClientResponse{
			Client:       &identityv1.OAuthClient{Name: "oauthClients/blog-web", ClientId: "blog-web"},
			ClientSecret: "pcs_initial_secret_once",
		},
		updateResp:  &identityv1.OAuthClient{Name: "oauthClients/blog-web", DisplayName: proto.String("Blog Updated")},
		disableResp: &identityv1.OAuthClient{Name: "oauthClients/blog-web", Status: identityv1.ClientStatus_CLIENT_STATUS_DISABLED},
		enableResp:  &identityv1.OAuthClient{Name: "oauthClients/blog-web", Status: identityv1.ClientStatus_CLIENT_STATUS_ACTIVE},
		createSecResp: &identityv1.CreateOAuthClientSecretResponse{
			Secret:      &identityv1.OAuthClientSecret{SecretId: "sec-2", Name: "轮换密钥", SecretPrefix: "pcs_abcd1234"},
			SecretValue: "pcs_rotated_secret_once",
		},
	}

	uc, err := NewOAuthClientUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}

	targetName := identityv1.NewOAuthClientName("blog-web")
	adminCtx := t.Context()

	// 1. ListOAuthClients forwards pagination/filtering/sorting and preserves optional TotalSize.
	listResp, err := uc.ListOAuthClients(adminCtx, &adminv1.ListOAuthClientsRequest{
		PageSize:     25,
		PageToken:    "cursor-1",
		Filter:       `source = "CLIENT_SOURCE_DYNAMIC"`,
		OrderBy:      "create_time desc",
		IncludeTotal: true,
	})
	if err != nil {
		t.Fatalf("ListOAuthClients err = %v", err)
	}
	if repo.lastList.GetPageSize() != 25 || repo.lastList.GetPageToken() != "cursor-1" ||
		repo.lastList.GetFilter() != `source = "CLIENT_SOURCE_DYNAMIC"` || repo.lastList.GetOrderBy() != "create_time desc" ||
		!repo.lastList.GetIncludeTotal() {
		t.Fatalf("unexpected ListOAuthClientsRequest: %+v", repo.lastList)
	}
	if len(listResp.GetClients()) != 1 || listResp.GetNextPageToken() != "cursor-2" || listResp.TotalSize == nil || listResp.GetTotalSize() != 2 {
		t.Fatalf("unexpected ListOAuthClientsResponse: %+v", listResp)
	}

	// 2. GetOAuthClient formats canonical resource name and rejects invalid OAuthClientName.
	if _, err := uc.GetOAuthClient(adminCtx, identityv1.NewOAuthClientName("bad/id")); err == nil {
		t.Fatal("GetOAuthClient(bad/id) succeeded, want validation error")
	}
	gotClient, err := uc.GetOAuthClient(adminCtx, targetName)
	if err != nil || gotClient.GetClientId() != "blog-web" || repo.lastGet.GetName() != "oauthClients/blog-web" {
		t.Fatalf("GetOAuthClient got=%+v req=%+v err=%v", gotClient, repo.lastGet, err)
	}

	// 3. CreateOAuthClient maps to downstream RegisterOAuthClient and returns one-time client_secret.
	createIn := &identityv1.OAuthClient{
		DisplayName:             proto.String("Blog Web"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		RedirectUris:            []string{"https://blog.example.com/callback"},
		AllowedGrantTypes:       []string{"authorization_code"},
		AllowedScopes:           []string{"openid", "profile"},
	}
	createResp, err := uc.CreateOAuthClient(adminCtx, &adminv1.CreateOAuthClientRequest{
		OauthClientId:     "blog-web",
		OauthClient:       createIn,
		InitialSecretName: "生产密钥",
	})
	if err != nil {
		t.Fatalf("CreateOAuthClient err = %v", err)
	}
	if repo.lastRegister.GetOauthClientId() != "blog-web" ||
		repo.lastRegister.GetInitialSecretName() != "生产密钥" ||
		repo.lastRegister.GetOauthClient().GetDisplayName() != "Blog Web" {
		t.Fatalf("unexpected RegisterOAuthClientRequest: %+v", repo.lastRegister)
	}
	if createResp.GetClient().GetName() != "oauthClients/blog-web" || createResp.GetClientSecret() != "pcs_initial_secret_once" {
		t.Fatalf("unexpected CreateOAuthClientResponse: %+v", createResp)
	}

	// 4. UpdateOAuthClient clones input without mutating caller's struct and enforces canonical Name.
	callerPatch := &identityv1.OAuthClient{
		Name:        "tampered/name",
		DisplayName: proto.String("Blog Updated"),
		Etag:        "etag-1",
	}
	mask := &fieldmaskpb.FieldMask{Paths: []string{"display_name"}}
	updated, err := uc.UpdateOAuthClient(adminCtx, targetName, callerPatch, mask)
	if err != nil {
		t.Fatalf("UpdateOAuthClient err = %v", err)
	}
	if callerPatch.Name != "tampered/name" {
		t.Fatalf("caller OAuthClient mutated: Name = %q", callerPatch.Name)
	}
	if repo.lastUpdate.GetOauthClient().GetName() != "oauthClients/blog-web" ||
		repo.lastUpdate.GetOauthClient().GetEtag() != "etag-1" ||
		!slices.Equal(repo.lastUpdate.GetUpdateMask().GetPaths(), []string{"display_name"}) ||
		updated.GetDisplayName() != "Blog Updated" {
		t.Fatalf("unexpected UpdateOAuthClient result: req=%+v resp=%+v", repo.lastUpdate, updated)
	}

	// 5. DisableOAuthClient, EnableOAuthClient, DeleteOAuthClient.
	disabled, err := uc.DisableOAuthClient(adminCtx, targetName, "etag-2")
	if err != nil || disabled.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_DISABLED ||
		repo.lastDisable.GetName() != "oauthClients/blog-web" || repo.lastDisable.GetEtag() != "etag-2" {
		t.Fatalf("DisableOAuthClient resp=%+v req=%+v err=%v", disabled, repo.lastDisable, err)
	}

	enabled, err := uc.EnableOAuthClient(adminCtx, targetName, "etag-3")
	if err != nil || enabled.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_ACTIVE ||
		repo.lastEnable.GetName() != "oauthClients/blog-web" || repo.lastEnable.GetEtag() != "etag-3" {
		t.Fatalf("EnableOAuthClient resp=%+v req=%+v err=%v", enabled, repo.lastEnable, err)
	}

	if err := uc.DeleteOAuthClient(adminCtx, targetName, "etag-4"); err != nil ||
		repo.lastDelete.GetName() != "oauthClients/blog-web" || repo.lastDelete.GetEtag() != "etag-4" {
		t.Fatalf("DeleteOAuthClient req=%+v err=%v", repo.lastDelete, err)
	}

	// 6. CreateOAuthClientSecret and DeleteOAuthClientSecret.
	secResp, err := uc.CreateOAuthClientSecret(adminCtx, targetName, "轮换密钥", expires)
	if err != nil {
		t.Fatalf("CreateOAuthClientSecret err = %v", err)
	}
	if repo.lastCreateSec.GetName() != "oauthClients/blog-web" ||
		repo.lastCreateSec.GetSecretName() != "轮换密钥" ||
		!repo.lastCreateSec.GetExpiresTime().AsTime().Equal(expires.AsTime()) ||
		secResp.GetSecret().GetSecretId() != "sec-2" ||
		secResp.GetSecretValue() != "pcs_rotated_secret_once" {
		t.Fatalf("CreateOAuthClientSecret req=%+v resp=%+v", repo.lastCreateSec, secResp)
	}

	if err := uc.DeleteOAuthClientSecret(adminCtx, targetName, "sec-1"); err != nil ||
		repo.lastDeleteSec.GetName() != "oauthClients/blog-web" ||
		repo.lastDeleteSec.GetSecretId() != "sec-1" {
		t.Fatalf("DeleteOAuthClientSecret req=%+v err=%v", repo.lastDeleteSec, err)
	}
}

func TestAccessUsecasePermissionsIncludesManageClients(t *testing.T) {
	granted := map[string]bool{
		PermAccessAdmin:   true,
		PermManageClients: true,
	}
	authz := newTestAuthorizer(t, func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Checks []struct {
				TupleKey struct {
					Relation string `json:"relation"`
					Object   string `json:"object"`
				} `json:"tuple_key"`
				CorrelationID string `json:"correlation_id"`
			} `json:"checks"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		result := make(map[string]any, len(payload.Checks))
		for _, item := range payload.Checks {
			result[item.CorrelationID] = map[string]bool{
				"allowed": item.TupleKey.Object == "platform:default" && granted[item.TupleKey.Relation],
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"result": result})
	})

	seedInit, err := NewSeedInitializer(
		&adminconf.Admin{BootstrapAdminEmail: proto.String("admin@plateau.local")},
		&stubAccessUserRepo{},
		&stubAccessSeedRepo{hasSuperAdmin: true},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	accessUC, err := NewAccessUsecase(authz, &stubAccessUserRepo{}, seedInit, nil)
	if err != nil {
		t.Fatal(err)
	}
	actor := security.Actor{Type: security.ActorTypeHuman, ID: "admin-1"}

	partial, err := accessUC.Permissions(t.Context(), actor)
	if err != nil {
		t.Fatalf("Permissions(partial) err = %v", err)
	}
	if !slices.Equal(partial, []string{"access_admin", "manage_clients"}) {
		t.Fatalf("Permissions(partial) = %v, want [access_admin manage_clients]", partial)
	}

	granted = map[string]bool{
		PermAccessAdmin:   true,
		PermManageUsers:   true,
		PermExpungeUsers:  true,
		PermManageClients: true,
		PermManageIdps:    true,
		PermReadAudit:     true,
		PermViewTenants:   true,
		PermManageTenants: true,
	}
	all, err := accessUC.Permissions(t.Context(), actor)
	if err != nil {
		t.Fatalf("Permissions(all) err = %v", err)
	}
	wantAll := []string{"access_admin", "manage_users", "expunge_users", "manage_clients", "manage_idps", "read_audit", "view_tenants", "manage_tenants"}
	if !slices.Equal(all, wantAll) {
		t.Fatalf("Permissions(all) = %v, want %v", all, wantAll)
	}
}
