package oidc

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Servora-Kit/plateau/security/internal/loopbackhttp"
)

// Option customizes RelyingParty or ServiceTokenMiddleware construction.
type Option func(*options)

type options struct {
	httpClient *http.Client
}

// WithHTTPClient overrides the underlying HTTP client transport; if Timeout is
// zero on the supplied client, the configured http_timeout is applied on a shallow copy.
func WithHTTPClient(client *http.Client) Option {
	return func(o *options) {
		o.httpClient = client
	}
}

func resolveHTTPClient(custom *http.Client, timeout time.Duration, issuerURL, internalURL *url.URL) *http.Client {
	var client *http.Client
	if custom == nil {
		client = loopbackhttp.NewClient(timeout)
	} else {
		cloned := *custom
		if cloned.Timeout <= 0 {
			cloned.Timeout = timeout
		}
		client = &cloned
	}

	if internalURL == nil || issuerURL == nil {
		return client
	}

	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	rewritten := *client
	rewritten.Transport = &internalRewriteTransport{
		base:             base,
		issuerScheme:     issuerURL.Scheme,
		issuerHost:       issuerURL.Host,
		issuerBasePath:   strings.TrimRight(issuerURL.Path, "/"),
		internalScheme:   internalURL.Scheme,
		internalHost:     internalURL.Host,
		internalBasePath: strings.TrimRight(internalURL.Path, "/"),
	}
	return &rewritten
}

func parseOptionalEndpointURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	u, err := parseEndpointURL(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid internal_url: %w", err)
	}
	return u, nil
}

type internalRewriteTransport struct {
	base             http.RoundTripper
	issuerScheme     string
	issuerHost       string
	issuerBasePath   string
	internalScheme   string
	internalHost     string
	internalBasePath string
}

func (t *internalRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL != nil &&
		strings.EqualFold(req.URL.Scheme, t.issuerScheme) &&
		strings.EqualFold(req.URL.Host, t.issuerHost) &&
		(t.issuerBasePath == "" || req.URL.Path == t.issuerBasePath || strings.HasPrefix(req.URL.Path, t.issuerBasePath+"/")) {
		cloned := req.Clone(req.Context())
		u := *req.URL
		u.Scheme = t.internalScheme
		u.Host = t.internalHost
		u.Path = t.internalBasePath + strings.TrimPrefix(req.URL.Path, t.issuerBasePath)
		u.RawPath = ""
		cloned.URL = &u
		cloned.Host = t.internalHost
		return t.base.RoundTrip(cloned)
	}
	return t.base.RoundTrip(req)
}
