package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/biz"
	"github.com/HoronLee/plateau/app/admin/service/internal/data"
	"github.com/HoronLee/plateau/app/admin/service/internal/service"
	"github.com/HoronLee/plateau/security/authn/session"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	httpsession "github.com/Servora-Kit/servora/security/session"
	"github.com/alexedwards/scs/v2"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	defaultAdminDSN   = "postgres://postgres:postgres@127.0.0.1:5432/admin?sslmode=disable"
	adminSessionName  = "admin_session"
	adminCallbackPath = "/v1/admin/auth/callback"
)

// Multiple Admin processes sharing the same DSN must resolve the same opaque cookie.
func newAdminSessionStore(t *testing.T, dsn string) *scs.SessionManager {
	t.Helper()
	database := &dbv1.Database{Dsn: dsn}
	db, closeDB, err := data.NewSQLDB(database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDB)
	manager, closeSessions, err := data.NewHTTPSessionManager(&sessionpb.Session{
		Lifetime: durationpb.New(time.Hour),
		Cookie:   &sessionpb.Cookie{Name: new(adminSessionName), Secure: new(false)},
	}, database, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeSessions)
	return manager
}

func newBrowserAuth(t *testing.T, manager *scs.SessionManager, adminOrigin string, cfg *oidcpb.OIDCClient, access *biz.AccessUsecase) (*bootstrapv1.App, *session.UserAuthenticator, *service.AuthService) {
	t.Helper()
	app := &bootstrapv1.App{Name: "admin.service", Version: "test", ExternalUrl: adminOrigin}
	cfg.RedirectUri = adminOrigin + adminCallbackPath
	cfg.CookieSecret = strings.Repeat("a", 32)
	authn, err := session.NewUserAuthenticator(manager)
	if err != nil {
		t.Fatal(err)
	}
	authSvc, err := service.NewAuthService(access, cfg, app, manager)
	if err != nil {
		t.Fatal(err)
	}
	return app, authn, authSvc
}

// Simulate a local session granted before the current account or role change.
func existingSession(t *testing.T, manager *scs.SessionManager, userID string) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	httpsession.LoadAndSave(manager)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := session.SaveUser(r.Context(), manager, &identityv1.User{UserId: userID}); err != nil {
			t.Fatal(err)
		}
	})).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return cookieByName(w.Result().Cookies(), manager.Cookie.Name)
}

// Each cross-origin hop receives only its own host's cookies, even on loopback test servers.
func loginAdmin(t *testing.T, adminOrigin, identityOrigin string, identitySession *http.Cookie, current, returnTo, wantLocation string) string {
	t.Helper()
	login, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/auth/login?return_to="+url.QueryEscape(returnTo), current, "")
	handshake := cookieByName(login.Cookies(), "admin_oidc_handshake")
	authorize, err := login.Location()
	if err != nil || login.StatusCode != http.StatusFound || handshake == nil || authorize.Scheme+"://"+authorize.Host != identityOrigin ||
		authorize.Query().Get("code_challenge_method") != "S256" || authorize.Query().Get("nonce") == "" || authorize.Query().Get("state") == "" {
		t.Fatal("expected Admin redirect to Identity with nonce, state and S256 PKCE")
	}
	res, _ := doJSON(t, http.MethodGet, authorize.String(), identityOrigin, "", identitySession)
	identityCallback, err := res.Location()
	if err != nil || res.StatusCode != http.StatusFound || identityCallback.Scheme+"://"+identityCallback.Host != identityOrigin {
		t.Fatal("expected Identity authorization callback")
	}
	res, _ = doJSON(t, http.MethodGet, identityCallback.String(), identityOrigin, "", identitySession)
	callback, err := res.Location()
	if err != nil || res.StatusCode != http.StatusFound || callback.Scheme+"://"+callback.Host+callback.Path != adminOrigin+adminCallbackPath || callback.Query().Get("code") == "" {
		t.Fatal("expected authorization code at Admin callback")
	}
	var prior *http.Cookie
	if current != "" {
		prior = &http.Cookie{Name: adminSessionName, Value: current}
	}
	res, _ = doJSON(t, http.MethodGet, callback.String(), adminOrigin, "", handshake, prior)
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != wantLocation || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Admin callback status=%d location=%q, want 302 %q and no-store", res.StatusCode, res.Header.Get("Location"), wantLocation)
	}
	cookie := cookieByName(res.Cookies(), adminSessionName)
	if strings.HasPrefix(wantLocation, "/login?error=") {
		if cookie != nil && cookie.Value != "" {
			t.Fatal("rejected login established an Admin session")
		}
		return ""
	}
	if cookie == nil || cookie.Value == "" || cookie.Value == current || !cookie.HttpOnly || cookie.Domain != "" || cookie.Path != "/" {
		t.Fatal("expected a rotated, host-only Admin cookie")
	}
	return cookie.Value
}

func testBrowserSessionLifecycle(t *testing.T, origin string, manager *scs.SessionManager, cookie *http.Cookie) {
	t.Helper()
	login, _ := doAdminJSON(t, http.MethodGet, origin+"/v1/admin/auth/login?return_to=/users", "", "")
	handshake := cookieByName(login.Cookies(), "admin_oidc_handshake")
	if login.StatusCode != http.StatusFound || handshake == nil || !handshake.HttpOnly || login.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("missing OIDC handshake or unsafe response headers")
	}
	failed, _ := doJSON(t, http.MethodGet, origin+adminCallbackPath+"?state=wrong&code=rejected", origin, "", handshake)
	if failed.StatusCode != http.StatusFound || failed.Header.Get("Location") != "/login?error=login_failed" || cookieByName(failed.Cookies(), adminSessionName) != nil {
		t.Fatal("invalid state must land on the login error page without an Admin session")
	}
	if cleared := cookieByName(failed.Cookies(), handshake.Name); cleared == nil || cleared.Value != "" {
		t.Fatal("failed callback did not clear the handshake")
	}
	// A forged callback cannot force logout, but a verified cancellation clears a prior identity.
	prior := existingSession(t, manager, "usr_full_admin")
	_, _ = doJSON(t, http.MethodGet, origin+adminCallbackPath+"?error=access_denied", origin, "", prior)
	if res, _ := doJSON(t, http.MethodGet, origin+"/v1/admin/access", origin, "", prior); res.StatusCode != http.StatusOK {
		t.Fatal("unverified callback logged out the existing user")
	}
	login, _ = doJSON(t, http.MethodGet, origin+"/v1/admin/auth/login", origin, "", prior)
	provider, err := login.Location()
	if err != nil {
		t.Fatal(err)
	}
	denial := url.Values{
		"error": {"access_denied"},
		"state": {provider.Query().Get("state")},
		"iss":   {provider.Scheme + "://" + provider.Host},
	}
	denied, _ := doJSON(t, http.MethodGet, origin+adminCallbackPath+"?"+denial.Encode(), origin, "", prior, cookieByName(login.Cookies(), "admin_oidc_handshake"))
	if denied.StatusCode != http.StatusFound || denied.Header.Get("Location") != "/login?error=access_denied" {
		t.Fatal("verified OIDC cancellation did not land on the access-denied page")
	}
	if res, _ := doJSON(t, http.MethodGet, origin+"/v1/admin/access", origin, "", prior); res.StatusCode != http.StatusUnauthorized {
		t.Fatal("verified OIDC cancellation retained the previous session")
	}
	for _, endpoint := range []string{"/v1/admin/auth/login", adminCallbackPath} {
		res, _ := doJSON(t, http.MethodPost, origin+endpoint, origin, "{}")
		if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != http.MethodGet {
			t.Fatalf("POST %s returned %d, want GET only", endpoint, res.StatusCode)
		}
	}
	stale := existingSession(t, manager, "usr_disabled")
	for _, endpoint := range []string{"/v1/admin/access", "/v1/admin/users"} {
		res, body := doJSON(t, http.MethodGet, origin+endpoint, origin, "", stale)
		assertErrorReason(t, res.StatusCode, body, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	}
	logout := origin + "/v1/admin/auth/logout"
	if res, _ := doJSON(t, http.MethodPost, logout, "https://attacker.example", "{}", cookie); res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin logout status=%d, want 403", res.StatusCode)
	}
	req, err := http.NewRequest(http.MethodPost, logout, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "text/plain")
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("non-JSON logout status=%d, want 415", res.StatusCode)
	}
	for _, sessionCookie := range []*http.Cookie{cookie, stale} {
		res, body := doJSON(t, http.MethodPost, logout, origin, "{}", sessionCookie)
		cleared := cookieByName(res.Cookies(), adminSessionName)
		if res.StatusCode != http.StatusOK || res.Header.Get("Location") != "" || strings.TrimSpace(string(body)) != "{}" || cleared == nil || cleared.Value != "" {
			t.Fatalf("local logout must clear cookie and return JSON: status=%d body=%s", res.StatusCode, body)
		}
		res, body = doJSON(t, http.MethodGet, origin+"/v1/admin/access", origin, "", sessionCookie)
		assertErrorReason(t, res.StatusCode, body, http.StatusUnauthorized, "SECURITY_ERROR_REASON_UNAUTHENTICATED")
	}
}
