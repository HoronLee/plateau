// Package loopbackhttp provides an outbound HTTP transport and dialer that resolves
// RFC 6761 localhost names ("localhost" and "*.localhost") directly to loopback
// without external DNS lookups and bypasses environment HTTP proxies for loopback hosts.
package loopbackhttp

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/Servora-Kit/plateau/security"
)

var defaultTransport = func() *http.Transport {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = func(req *http.Request) (*url.URL, error) {
		if security.IsLoopbackHost(req.URL.Hostname()) {
			return nil, nil
		}
		return http.ProxyFromEnvironment(req)
	}
	base.DialContext = NewDialContext(nil)
	return base
}()

// NewDialContext wraps dialer so RFC 6761 localhost names ("localhost" and "*.localhost")
// dial loopback directly without external DNS lookup, preserving HTTP Host headers and TLS SNI.
func NewDialContext(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || !security.IsLoopbackHost(host) {
			return dialer.DialContext(ctx, network, addr)
		}
		if _, parseErr := netip.ParseAddr(strings.TrimSpace(host)); parseErr == nil {
			return dialer.DialContext(ctx, network, addr)
		}
		if strings.HasSuffix(network, "6") {
			return dialer.DialContext(ctx, network, net.JoinHostPort("::1", port))
		}
		conn, firstErr := dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		if firstErr == nil || strings.HasSuffix(network, "4") || ctx.Err() != nil {
			return conn, firstErr
		}
		if conn6, err6 := dialer.DialContext(ctx, network, net.JoinHostPort("::1", port)); err6 == nil {
			return conn6, nil
		}
		return nil, firstErr
	}
}

// NewClient returns an HTTP client backed by a shared transport cloned from
// http.DefaultTransport that resolves RFC 6761 localhost names directly to loopback
// and bypasses environment HTTP proxies for loopback hosts.
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: defaultTransport,
	}
}
