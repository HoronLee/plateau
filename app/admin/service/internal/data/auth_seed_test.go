package data

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	fgaclient "github.com/openfga/go-sdk/client"
)

func TestAdminSeedRepoHasSuperAdminAndEnsureAdminTuple(t *testing.T) {
	var (
		hasTuple      bool
		lastReadBody  map[string]any
		lastWriteBody map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/read"):
			lastReadBody = nil
			_ = json.NewDecoder(r.Body).Decode(&lastReadBody)
			tuples := []any{}
			if hasTuple {
				tuples = append(tuples, map[string]any{
					"key": map[string]string{
						"user":     "user:existing-admin",
						"relation": "super_admin",
						"object":   "platform:default",
					},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tuples": tuples})
		case strings.HasSuffix(r.URL.Path, "/write"):
			lastWriteBody = nil
			_ = json.NewDecoder(r.Body).Decode(&lastWriteBody)
			hasTuple = true
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               srv.URL,
		StoreId:              "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		AuthorizationModelId: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
	})
	if err != nil {
		t.Fatalf("NewSdkClient: %v", err)
	}
	repo, err := NewAdminSeedRepo(&Data{fga: cli})
	if err != nil {
		t.Fatalf("NewAdminSeedRepo: %v", err)
	}

	got, err := repo.HasSuperAdmin(t.Context())
	if err != nil || got {
		t.Fatalf("HasSuperAdmin(empty) = (%v, %v), want (false, nil)", got, err)
	}
	if pageSize, ok := lastReadBody["page_size"].(float64); !ok || pageSize != 1 {
		t.Fatalf("read page_size = %v, want 1", lastReadBody["page_size"])
	}
	tupleKey, _ := lastReadBody["tuple_key"].(map[string]any)
	if tupleKey["relation"] != "super_admin" || tupleKey["object"] != "platform:default" {
		t.Fatalf("unexpected read tuple_key: %+v", tupleKey)
	}

	if err := repo.EnsureAdminTuple(t.Context(), "u-bootstrap"); err != nil {
		t.Fatalf("EnsureAdminTuple: %v", err)
	}
	writes, _ := lastWriteBody["writes"].(map[string]any)
	if writes["on_duplicate"] != "ignore" {
		t.Fatalf("write on_duplicate = %v, want ignore", writes["on_duplicate"])
	}

	got, err = repo.HasSuperAdmin(t.Context())
	if err != nil || !got {
		t.Fatalf("HasSuperAdmin(after write) = (%v, %v), want (true, nil)", got, err)
	}
}
