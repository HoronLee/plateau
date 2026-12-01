package security

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/go-kratos/kratos/v3/transport"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/grpc/peer"
)

// ClientMetaFromHTTPRequest extracts request correlation ID, client IP, and User-Agent from a standard *http.Request.
func ClientMetaFromHTTPRequest(r *http.Request) (requestID, clientIP, userAgent string) {
	if r == nil {
		return "", "", ""
	}
	requestID = strings.TrimSpace(r.Header.Get("X-Request-Id"))
	userAgent = strings.TrimSpace(r.UserAgent())
	clientIP = forwardedIP(r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Real-Ip"))
	if clientIP == "" {
		clientIP = stripPort(r.RemoteAddr)
	}
	return requestID, clientIP, userAgent
}

// ClientMetaFromContext extracts best-effort request correlation ID, client IP
// (preferring first X-Forwarded-For hop, X-Real-Ip, HTTP RemoteAddr, then gRPC peer),
// and User-Agent from a Kratos server context.
func ClientMetaFromContext(ctx context.Context) (requestID, clientIP, userAgent string) {
	if tr, ok := transport.FromServerContext(ctx); ok && tr != nil {
		if hdr := tr.RequestHeader(); hdr != nil {
			requestID = strings.TrimSpace(hdr.Get("X-Request-Id"))
			userAgent = strings.TrimSpace(hdr.Get("User-Agent"))
			clientIP = forwardedIP(hdr.Get("X-Forwarded-For"), hdr.Get("X-Real-Ip"))
		}
		if clientIP == "" {
			if ht, isHTTP := tr.(khttp.Transporter); isHTTP && ht.Request() != nil {
				clientIP = stripPort(ht.Request().RemoteAddr)
			}
		}
	}
	if clientIP == "" {
		if p, ok := peer.FromContext(ctx); ok && p != nil && p.Addr != nil {
			clientIP = stripPort(p.Addr.String())
		}
	}
	return requestID, clientIP, userAgent
}

func forwardedIP(xff, xri string) string {
	if xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := stripPort(first); ip != "" {
			return ip
		}
	}
	return stripPort(xri)
}

func stripPort(addr string) string {
	addr = strings.TrimSpace(addr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}
