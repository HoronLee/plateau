// Package safehttp provides an SSRF-hardened outbound HTTP client and bounded response reader.
package safehttp

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/internal/loopbackhttp"
	"github.com/doyensec/safeurl"
)

const (
	defaultTimeout       = 5 * time.Second
	maxSameOriginHops    = 3
	loopbackDialDeadline = 5 * time.Second
)

// DefaultFakeIPCIDRs lists the standard TUN Fake-IP reservation ranges used by
// local proxy engines (Clash, Mihomo, Sing-box, Surge):
//   - 198.18.0.0/15 (RFC 2544 IPv4 benchmarking, standard IPv4 fake-ip-range)
//   - fc00::/18     (Sing-box / Mihomo default IPv6 fake-ip-range6)
//   - 2001:2::/48   (RFC 5180 IPv6 benchmarking)
var DefaultFakeIPCIDRs = []string{
	"198.18.0.0/15",
	"fc00::/18",
	"2001:2::/48",
}

var (
	// ErrBodyTooLarge indicates that a response stream exceeded the configured byte ceiling.
	ErrBodyTooLarge = errors.New("safehttp: response body exceeds limit")
	// ErrCrossOriginRedirect indicates that an upstream response attempted to redirect across origins.
	ErrCrossOriginRedirect = errors.New("safehttp: cross-origin redirect is not allowed")
)

type config struct {
	timeout           time.Duration
	allowLoopbackHTTP bool
	allowFakeIP       bool
	allowedCIDRs      []string
}

// Option customizes NewClient behavior.
type Option func(*config)

// WithTimeout overrides the default 5s end-to-end request timeout.
func WithTimeout(timeout time.Duration) Option {
	return func(c *config) {
		c.timeout = timeout
	}
}

// WithAllowLoopbackHTTP permits plain HTTP requests targeting RFC 6761 / IP loopback hosts
// on arbitrary ports for local development and integration testing.
func WithAllowLoopbackHTTP(allow bool) Option {
	return func(c *config) {
		c.allowLoopbackHTTP = allow
	}
}

// WithAllowFakeIP permits HTTPS (port 443) connections to [DefaultFakeIPCIDRs]
// so local development behind TUN Fake-IP proxies works without disabling SSRF
// checks on private, loopback, or cloud-metadata addresses.
func WithAllowFakeIP(allow bool) Option {
	return func(c *config) {
		c.allowFakeIP = allow
	}
}

// WithAllowedCIDRs permits HTTPS (port 443) connections to specific additional CIDRs
// alongside normal public unicast addresses.
func WithAllowedCIDRs(cidrs ...string) Option {
	return func(c *config) {
		c.allowedCIDRs = append(c.allowedCIDRs, cidrs...)
	}
}

// NewClient constructs a standard *http.Client backed by doyensec/safeurl.
// By default only HTTPS on port 443 targeting public unicast addresses is allowed,
// credentials in URLs are rejected, and cross-origin redirects are blocked.
func NewClient(opts ...Option) (*http.Client, error) {
	cfg := config{timeout: defaultTimeout}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.timeout <= 0 {
		return nil, fmt.Errorf("safehttp: timeout must be positive")
	}

	extraCIDRs := slices.Clone(cfg.allowedCIDRs)
	if cfg.allowFakeIP {
		extraCIDRs = append(extraCIDRs, DefaultFakeIPCIDRs...)
	}
	normalizedCIDRs := make([]string, 0, len(extraCIDRs))
	for _, raw := range extraCIDRs {
		trimmed := strings.TrimSpace(raw)
		prefix, err := netip.ParsePrefix(trimmed)
		if err != nil {
			return nil, fmt.Errorf("safehttp: invalid allowed CIDR %q: %w", raw, err)
		}
		canonical := prefix.Masked().String()
		if !slices.Contains(normalizedCIDRs, canonical) {
			normalizedCIDRs = append(normalizedCIDRs, canonical)
		}
	}

	newBaseBuilder := func() *safeurl.WrappedClient {
		return safeurl.Client(
			safeurl.GetConfigBuilder().
				SetTimeout(cfg.timeout).
				SetAllowedSchemes("https").
				SetAllowedPorts(443).
				EnableIPv6(true).
				AllowSendingCredentials(false).
				SetCheckRedirect(noRedirect).
				Build(),
		)
	}

	rt := &roundTripper{safe: newBaseBuilder()}
	if len(normalizedCIDRs) > 0 {
		rt.cidrAllowed = safeurl.Client(
			safeurl.GetConfigBuilder().
				SetTimeout(cfg.timeout).
				SetAllowedSchemes("https").
				SetAllowedPorts(443).
				EnableIPv6(true).
				AllowSendingCredentials(false).
				SetCheckRedirect(noRedirect).
				SetAllowedIPsCIDR(normalizedCIDRs...).
				Build(),
		)
	}
	if cfg.allowLoopbackHTTP {
		rt.loopback = newLoopbackTransport()
	}

	return &http.Client{
		Timeout:   cfg.timeout,
		Transport: rt,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxSameOriginHops {
				return fmt.Errorf("safehttp: stopped after %d redirects", maxSameOriginHops)
			}
			if !sameOrigin(via[len(via)-1].URL, req.URL) {
				return ErrCrossOriginRedirect
			}
			return nil
		},
	}, nil
}

// ReadBounded reads all bytes from r up to maxBytes, returning ErrBodyTooLarge if exceeded.
func ReadBounded(r io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("safehttp: maxBytes must be positive")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrBodyTooLarge
	}
	return data, nil
}

type roundTripper struct {
	safe        *safeurl.WrappedClient
	cidrAllowed *safeurl.WrappedClient
	loopback    *http.Transport
}

func (rt *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.RequestURI = ""
	if rt.loopback != nil && isAllowedLoopbackHTTP(cloned.URL) {
		return rt.loopback.RoundTrip(cloned)
	}
	resp, err := rt.safe.Do(cloned)
	var ipErr *safeurl.AllowedIPError
	if err != nil && rt.cidrAllowed != nil && errors.As(err, &ipErr) && canReplayRequest(req) {
		retry := req.Clone(req.Context())
		retry.RequestURI = ""
		if req.GetBody != nil {
			body, bodyErr := req.GetBody()
			if bodyErr != nil {
				return nil, bodyErr
			}
			retry.Body = body
		}
		return rt.cidrAllowed.Do(retry)
	}
	return resp, err
}

func canReplayRequest(req *http.Request) bool {
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

func isAllowedLoopbackHTTP(u *url.URL) bool {
	if u == nil || !strings.EqualFold(u.Scheme, "http") || u.User != nil {
		return false
	}
	return security.IsLoopbackHost(u.Hostname())
}

func newLoopbackTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout: loopbackDialDeadline,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			addr, err := netip.ParseAddr(host)
			if err != nil || !addr.Unmap().IsLoopback() {
				return fmt.Errorf("safehttp: resolved address %q is not loopback", host)
			}
			return nil
		},
	}
	return &http.Transport{
		DialContext: loopbackhttp.NewDialContext(dialer),
	}
}

func noRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}
