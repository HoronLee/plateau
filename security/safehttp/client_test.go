package safehttp_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Servora-Kit/plateau/security/safehttp"
	"github.com/doyensec/safeurl"
)

func TestNewClientValidation(t *testing.T) {
	if _, err := safehttp.NewClient(safehttp.WithTimeout(0)); err == nil {
		t.Fatal("expected error for zero timeout")
	}
	if _, err := safehttp.NewClient(safehttp.WithAllowedCIDRs("invalid-cidr")); err == nil {
		t.Fatal("expected error for invalid CIDR")
	}
}

func TestNewClientBlocksUnsafeTargets(t *testing.T) {
	client, err := safehttp.NewClient(safehttp.WithTimeout(time.Second))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	blocked := []string{
		"http://127.0.0.1:8080/meta.json",
		"https://127.0.0.1/meta.json",
		"https://10.0.0.1/meta.json",
		"https://169.254.169.254/latest/meta-data/",
		"https://[::1]/meta.json",
		"https://user:secret@example.com/meta.json",
		"https://example.com:8443/meta.json",
		"ftp://example.com/meta.json",
	}

	for _, target := range blocked {
		resp, err := client.Get(target)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil {
			t.Errorf("Get(%q) unexpectedly succeeded", target)
		}
	}
}

func TestNewClientLoopbackDevAndRedirectPolicy(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("safe-payload"))
		case "/same-origin":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/cross-origin":
			http.Redirect(w, r, other.URL+"/ok", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	strictClient, err := safehttp.NewClient()
	if err != nil {
		t.Fatalf("NewClient strict: %v", err)
	}
	if resp, err := strictClient.Get(srv.URL + "/ok"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("strict client should block loopback HTTP")
	}

	devClient, err := safehttp.NewClient(safehttp.WithAllowLoopbackHTTP(true))
	if err != nil {
		t.Fatalf("NewClient loopback: %v", err)
	}

	resp, err := devClient.Get(srv.URL + "/same-origin")
	if err != nil {
		t.Fatalf("same-origin redirect failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := safehttp.ReadBounded(resp.Body, 64)
	if err != nil || string(body) != "safe-payload" {
		t.Fatalf("body = %q, err = %v", string(body), err)
	}

	crossResp, err := devClient.Get(srv.URL + "/cross-origin")
	if crossResp != nil {
		_ = crossResp.Body.Close()
	}
	if !errors.Is(err, safehttp.ErrCrossOriginRedirect) {
		t.Fatalf("cross-origin redirect err = %v, want ErrCrossOriginRedirect", err)
	}
}

func TestReadBounded(t *testing.T) {
	if _, err := safehttp.ReadBounded(strings.NewReader("abc"), 0); err == nil {
		t.Fatal("expected error for non-positive limit")
	}

	exact, err := safehttp.ReadBounded(bytes.NewReader([]byte("12345")), 5)
	if err != nil || string(exact) != "12345" {
		t.Fatalf("exact read = %q, err = %v", string(exact), err)
	}

	if _, err := safehttp.ReadBounded(bytes.NewReader([]byte("123456")), 5); !errors.Is(err, safehttp.ErrBodyTooLarge) {
		t.Fatalf("oversized read err = %v, want ErrBodyTooLarge", err)
	}
}

func TestNewClientAllowFakeIPPreservesPrivateSSRFBlock(t *testing.T) {
	strictClient, err := safehttp.NewClient(safehttp.WithTimeout(40 * time.Millisecond))
	if err != nil {
		t.Fatalf("NewClient strict: %v", err)
	}
	var ipErr *safeurl.AllowedIPError
	if resp, err := strictClient.Get("https://198.18.32.222/oauth/metadata"); err == nil || !errors.As(err, &ipErr) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("strict client err = %v, want *safeurl.AllowedIPError", err)
	}

	fakeIPClient, err := safehttp.NewClient(
		safehttp.WithTimeout(40*time.Millisecond),
		safehttp.WithAllowFakeIP(true),
	)
	if err != nil {
		t.Fatalf("NewClient WithAllowFakeIP: %v", err)
	}
	if resp, err := fakeIPClient.Get("https://198.18.32.222/oauth/metadata"); err != nil {
		var blockedErr *safeurl.AllowedIPError
		if errors.As(err, &blockedErr) {
			t.Fatalf("WithAllowFakeIP still blocked 198.18.32.222 in allowlist: %v", err)
		}
	} else {
		_ = resp.Body.Close()
	}

	// RFC 1918, loopback, and cloud metadata IPs must STILL be blocked immediately by AllowedIPError.
	for _, forbidden := range []string{
		"https://127.0.0.1/meta",
		"https://10.0.0.1/meta",
		"https://192.168.1.1/meta",
		"https://169.254.169.254/latest/meta-data/",
	} {
		var blockedErr *safeurl.AllowedIPError
		resp, err := fakeIPClient.Get(forbidden)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil || !errors.As(err, &blockedErr) {
			t.Fatalf("WithAllowFakeIP failed to block %q with AllowedIPError: %v", forbidden, err)
		}
	}
}
