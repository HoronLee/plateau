package data

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	"github.com/HoronLee/plateau/security/authz/openfga"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/proto"
)

func newTestOpenFGAAuthorizer(t *testing.T, objectsByKey map[string][]string) (*openfga.Authorizer, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			User     string `json:"user"`
			Relation string `json:"relation"`
			Type     string `json:"type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"objects": objectsByKey[req.Type+"#"+req.Relation],
		})
	}))
	t.Cleanup(srv.Close)

	sdk, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               srv.URL,
		StoreId:              "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		AuthorizationModelId: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
		RetryParams:          &fgasdk.RetryParams{MaxRetry: 1, MinWaitInMs: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := openfga.NewDefault(sdk)
	if err != nil {
		t.Fatal(err)
	}
	return authorizer, &calls
}

func TestNewGroupsResolverFirstMatchUnionAndUnmappedClient(t *testing.T) {
	authorizer, calls := newTestOpenFGAAuthorizer(t, map[string][]string{
		"project#can_manage_devops": {"project:p1"},
		"project#can_view_devops":   {"project:p1", "project:p2"},
		"organization#can_manage":   {"organization:o1"},
		"organization#can_view":     {"organization:o1", "organization:o2"},
	})

	cfg := &identityconf.OIDC{
		Clients: []*identityconf.OAuthClient{
			{
				ClientId:          proto.String("argocd"),
				Trusted:           true,
				AllowedScopes:     []string{"openid", "groups"},
				AllowedGrantTypes: []string{"authorization_code"},
				GroupMappings: []*identityconf.GroupMapping{
					{
						ResourceType: proto.String("project"),
						Relations:    []string{"can_manage_devops", "can_view_devops"},
						FirstMatch:   true,
					},
				},
			},
			{
				ClientId:          proto.String("observability"),
				Trusted:           true,
				AllowedScopes:     []string{"openid", "groups"},
				AllowedGrantTypes: []string{"authorization_code"},
				GroupMappings: []*identityconf.GroupMapping{
					{
						ResourceType: proto.String("organization"),
						Relations:    []string{"can_manage", "can_view"},
						FirstMatch:   false,
					},
				},
			},
			{
				ClientId:          proto.String("console"),
				Trusted:           true,
				AllowedScopes:     []string{"openid"},
				AllowedGrantTypes: []string{"authorization_code"},
			},
		},
	}

	resolver, err := NewGroupsResolver(cfg, authorizer)
	if err != nil {
		t.Fatalf("NewGroupsResolver() error = %v", err)
	}

	// Unmapped client performs zero OpenFGA queries.
	gotConsole, err := resolver(t.Context(), "u-1", "console")
	if err != nil {
		t.Fatalf("resolver(console) error = %v", err)
	}
	if len(gotConsole) != 0 || calls.Load() != 0 {
		t.Fatalf("console groups=%v calls=%d, want empty and 0 calls", gotConsole, calls.Load())
	}

	// first_match=true keeps only the highest-priority relation per resource ID (p1 gets manage only, p2 gets view).
	gotArgo, err := resolver(t.Context(), "u-1", "argocd")
	if err != nil {
		t.Fatalf("resolver(argocd) error = %v", err)
	}
	wantArgo := []string{
		"project:p1:can_manage_devops",
		"project:p2:can_view_devops",
	}
	if !slices.Equal(gotArgo, wantArgo) {
		t.Fatalf("argocd groups = %v, want %v", gotArgo, wantArgo)
	}

	// first_match=false returns the union of all matched relations for each resource ID.
	gotObs, err := resolver(t.Context(), "u-1", "observability")
	if err != nil {
		t.Fatalf("resolver(observability) error = %v", err)
	}
	wantObs := []string{
		"organization:o1:can_manage",
		"organization:o1:can_view",
		"organization:o2:can_view",
	}
	if !slices.Equal(gotObs, wantObs) {
		t.Fatalf("observability groups = %v, want %v", gotObs, wantObs)
	}
}

func TestNewGroupsResolverConfigValidation(t *testing.T) {
	authorizer, _ := newTestOpenFGAAuthorizer(t, nil)
	cases := []struct {
		name string
		cfg  *identityconf.OIDC
	}{
		{
			name: "untrusted client",
			cfg: &identityconf.OIDC{
				Clients: []*identityconf.OAuthClient{{
					ClientId:      proto.String("ext"),
					Trusted:       false,
					AllowedScopes: []string{"openid", "groups"},
					GroupMappings: []*identityconf.GroupMapping{{
						ResourceType: proto.String("project"),
						Relations:    []string{"can_view"},
					}},
				}},
			},
		},
		{
			name: "missing groups scope",
			cfg: &identityconf.OIDC{
				Clients: []*identityconf.OAuthClient{{
					ClientId:      proto.String("console"),
					Trusted:       true,
					AllowedScopes: []string{"openid"},
					GroupMappings: []*identityconf.GroupMapping{{
						ResourceType: proto.String("project"),
						Relations:    []string{"can_view"},
					}},
				}},
			},
		},
		{
			name: "empty resource type",
			cfg: &identityconf.OIDC{
				Clients: []*identityconf.OAuthClient{{
					ClientId:      proto.String("argocd"),
					Trusted:       true,
					AllowedScopes: []string{"openid", "groups"},
					GroupMappings: []*identityconf.GroupMapping{{
						ResourceType: proto.String(" "),
						Relations:    []string{"can_view"},
					}},
				}},
			},
		},
		{
			name: "empty relations",
			cfg: &identityconf.OIDC{
				Clients: []*identityconf.OAuthClient{{
					ClientId:      proto.String("argocd"),
					Trusted:       true,
					AllowedScopes: []string{"openid", "groups"},
					GroupMappings: []*identityconf.GroupMapping{{
						ResourceType: proto.String("project"),
					}},
				}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewGroupsResolver(tc.cfg, authorizer); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}
