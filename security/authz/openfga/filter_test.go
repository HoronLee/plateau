package openfga

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	security "github.com/HoronLee/plateau/security"
	authzpb "github.com/Servora-Kit/servora/api/go/servora/security/authz/v1"
	"github.com/Servora-Kit/servora/transport/rules"
)

func TestNewOperationFilterDeduplicatesStaticRulesAndKeepsDynamic(t *testing.T) {
	client, calls := sdkClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Checks []struct {
				CorrelationID string `json:"correlation_id"`
				TupleKey      struct {
					Relation string `json:"relation"`
				} `json:"tuple_key"`
			} `json:"checks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode batch check: %v", err)
		}
		if len(req.Checks) != 2 {
			t.Fatalf("expected 2 deduplicated checks, got %d", len(req.Checks))
		}
		result := make(map[string]any, len(req.Checks))
		for _, item := range req.Checks {
			result[item.CorrelationID] = map[string]any{
				"allowed": item.TupleKey.Relation == "can_read_users",
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"result": result})
	})

	authorizer, err := NewDefault(client)
	if err != nil {
		t.Fatal(err)
	}

	ruleTable := map[string]*authzpb.AuthzRule{
		"/svc/PublicInfo": {Mode: authzpb.AuthzMode_AUTHZ_MODE_NONE},
		"/svc/ListUsers": {
			Mode:         authzpb.AuthzMode_AUTHZ_MODE_REQUIRED,
			Action:       "can_read_users",
			ResourceType: "platform",
			Target:       &authzpb.AuthzRule_ResourceId{ResourceId: "default"},
		},
		"/svc/GetUser": {
			Mode:         authzpb.AuthzMode_AUTHZ_MODE_REQUIRED,
			Action:       "can_read_users",
			ResourceType: "platform",
			Target:       &authzpb.AuthzRule_ResourceId{ResourceId: "default"},
		},
		"/svc/DeleteUser": {
			Mode:         authzpb.AuthzMode_AUTHZ_MODE_REQUIRED,
			Action:       "can_manage_users",
			ResourceType: "platform",
			Target:       &authzpb.AuthzRule_ResourceId{ResourceId: "default"},
		},
		"/svc/GetDocByField": {
			Mode:         authzpb.AuthzMode_AUTHZ_MODE_REQUIRED,
			Action:       "reader",
			ResourceType: "document",
			Target:       &authzpb.AuthzRule_ResourceIdField{ResourceIdField: "id"},
		},
		"/svc/GetServiceByResourceName": {
			Mode:         authzpb.AuthzMode_AUTHZ_MODE_REQUIRED,
			Action:       "can_view",
			ResourceType: "project",
			Target: &authzpb.AuthzRule_ResourceName{
				ResourceName: &authzpb.ResourceNameTarget{
					Field:    "name",
					Pattern:  "projects/{project}/locations/{location}/services/{service}",
					Variable: "project",
				},
			},
		},
		"/svc/BadResourceName": {
			Mode:         authzpb.AuthzMode_AUTHZ_MODE_REQUIRED,
			Action:       "can_view",
			ResourceType: "project",
			Target: &authzpb.AuthzRule_ResourceName{
				ResourceName: &authzpb.ResourceNameTarget{
					Field:   "name",
					Pattern: "projects/{project}/locations/{location}",
				},
			},
		},
	}

	filter := NewOperationFilter(authorizer, rules.WithFuncs(func() map[string]*authzpb.AuthzRule { return ruleTable }))
	actor := security.Actor{Type: security.ActorTypeHuman, ID: "u-reader"}
	got, err := filter(context.Background(), actor, []string{
		"/svc/PublicInfo",
		"/svc/ListUsers",
		"/svc/GetUser",
		"/svc/DeleteUser",
		"/svc/GetDocByField",
		"/svc/GetServiceByResourceName",
		"/svc/BadResourceName",
		"/svc/Unconfigured",
	})
	if err != nil {
		t.Fatalf("filter error: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 BatchCheck call, got %d", calls.Load())
	}

	want := map[string]bool{
		"/svc/PublicInfo":               true,
		"/svc/ListUsers":                true,
		"/svc/GetUser":                  true,
		"/svc/DeleteUser":               false,
		"/svc/GetDocByField":            true,
		"/svc/GetServiceByResourceName": true,
		"/svc/BadResourceName":          false,
		"/svc/Unconfigured":             false,
	}
	for op, expected := range want {
		if got[op] != expected {
			t.Errorf("got[%q] = %v, want %v", op, got[op], expected)
		}
	}

	if _, err := filter(context.Background(), security.Actor{Type: security.ActorTypeAnonymous}, []string{"/svc/PublicInfo"}); err == nil {
		t.Fatal("expected unauthenticated error for anonymous actor")
	}
}
