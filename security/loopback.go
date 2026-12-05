package security

import (
	"net/netip"
	"strings"
)

// IsLoopbackHost reports whether host is an IP loopback literal (127.0.0.0/8 or ::1)
// or a RFC 6761 localhost name ("localhost" or non-empty "*.localhost").
func IsLoopbackHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" {
		return false
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.Unmap().IsLoopback()
	}
	h = strings.ToLower(h)
	return h == "localhost" || (strings.HasSuffix(h, ".localhost") && !strings.HasPrefix(h, ".") && !strings.Contains(h, ".."))
}

// IsInternalServiceHost reports whether host is a Kubernetes cluster-internal
// Service DNS name (single-label RFC 1123 service name such as "identity-service",
// or "*.svc" / "*.svc.cluster.local"). Do NOT use this on user-supplied URLs.
func IsInternalServiceHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "localhost" {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	if !strings.Contains(h, ".") {
		return isValidDNSLabel(h)
	}
	var prefix string
	switch {
	case strings.HasSuffix(h, ".svc.cluster.local"):
		prefix = strings.TrimSuffix(h, ".svc.cluster.local")
	case strings.HasSuffix(h, ".svc"):
		prefix = strings.TrimSuffix(h, ".svc")
	default:
		return false
	}
	parts := strings.Split(prefix, ".")
	if len(parts) == 0 || len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !isValidDNSLabel(p) {
			return false
		}
	}
	return true
}

func isValidDNSLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := range len(label) {
		ch := label[i]
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
			return false
		}
	}
	return true
}
