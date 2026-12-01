package security

import (
	"context"
	"net"
	"testing"

	"github.com/go-kratos/kratos/v3/transport"
	"google.golang.org/grpc/peer"
)

type stubHeader map[string]string

func (h stubHeader) Get(key string) string      { return h[key] }
func (h stubHeader) Set(key, val string)        { h[key] = val }
func (h stubHeader) Add(key, val string)        { h[key] = val }
func (h stubHeader) Keys() []string             { return nil }
func (h stubHeader) Values(key string) []string { return []string{h[key]} }

type stubTransport struct {
	header stubHeader
}

func (s stubTransport) Kind() transport.Kind            { return transport.KindHTTP }
func (s stubTransport) Endpoint() string                { return "" }
func (s stubTransport) Operation() string               { return "/test/Op" }
func (s stubTransport) RequestHeader() transport.Header { return s.header }
func (s stubTransport) ReplyHeader() transport.Header   { return stubHeader{} }

func TestClientMetaFromContext(t *testing.T) {
	t.Parallel()

	ctx := transport.NewServerContext(context.Background(), stubTransport{
		header: stubHeader{
			"X-Request-Id":    "req-1",
			"User-Agent":      "TestAgent/1.0",
			"X-Forwarded-For": "203.0.113.9, 10.0.0.1",
		},
	})
	reqID, ip, ua := ClientMetaFromContext(ctx)
	if reqID != "req-1" || ip != "203.0.113.9" || ua != "TestAgent/1.0" {
		t.Fatalf("got (%q, %q, %q), want (req-1, 203.0.113.9, TestAgent/1.0)", reqID, ip, ua)
	}

	peerCtx := peer.NewContext(context.Background(), &peer.Peer{
		Addr: &net.TCPAddr{IP: net.ParseIP("198.51.100.4"), Port: 54321},
	})
	_, peerIP, _ := ClientMetaFromContext(peerCtx)
	if peerIP != "198.51.100.4" {
		t.Fatalf("peerIP = %q, want 198.51.100.4", peerIP)
	}
}
