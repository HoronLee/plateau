package service

import "testing"

func TestAdminReturnTo(t *testing.T) {
	for _, raw := range []string{
		"", "https://attacker.example/", "//attacker.example", `/\attacker.example`,
		"/%2fattacker.example", "/%5Cattacker.example", "/%252fattacker.example", "/%0aLocation:evil",
		"/a/..//attacker.example", "/%2e%2e/v1/admin/auth/login", "/v1/admin/auth/callback?code=bad",
		"/login?redirect=/users", "/login/", "/v1/admin/auth/login?return_to=/login",
	} {
		if got := adminReturnTo(raw); got != "/" {
			t.Errorf("unsafe return address %q redirected to %q", raw, got)
		}
	}
	for _, raw := range []string{"/", "/?page=1", "/users/?page=2#details", "/audit?filter=a%20b", "/users/%E6%9D%8E"} {
		if got := adminReturnTo(raw); got != raw {
			t.Errorf("return address %q redirected to %q", raw, got)
		}
	}
}
