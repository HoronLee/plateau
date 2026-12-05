package security

import "testing"

func TestIsLoopbackHost(t *testing.T) {
	allowed := []string{
		"localhost",
		"LOCALHOST",
		"127.0.0.1",
		"127.0.0.2",
		"::1",
		"::ffff:127.0.0.1",
		"id.localhost",
		"id.plateau.localhost",
		"ADMIN.Plateau.LocalHost",
	}
	for _, host := range allowed {
		if !IsLoopbackHost(host) {
			t.Errorf("IsLoopbackHost(%q) = false, want true", host)
		}
	}

	rejected := []string{
		"",
		"   ",
		".localhost",
		"..localhost",
		"foo..localhost",
		".id.plateau.localhost",
		"localhost.",
		"evil-localhost.com",
		"id.localhost.evil.com",
		"192.168.1.1",
		"10.0.0.1",
	}
	for _, host := range rejected {
		if IsLoopbackHost(host) {
			t.Errorf("IsLoopbackHost(%q) = true, want false", host)
		}
	}
}

func TestIsInternalServiceHost(t *testing.T) {
	allowed := []string{
		"identity-service",
		"IDENTITY-SERVICE",
		"identity-service.plateau.svc",
		"identity-service.plateau.svc.cluster.local",
		"identity.svc.cluster.local",
	}
	for _, host := range allowed {
		if !IsInternalServiceHost(host) {
			t.Errorf("IsInternalServiceHost(%q) = false, want true", host)
		}
	}

	rejected := []string{
		"",
		"localhost",
		"127.0.0.1",
		"10.0.0.1",
		"-bad-label",
		"bad-label-",
		"evil-localhost.com",
		"id.plateau.localhost",
		"a.b.c.svc.cluster.local",
		"identity-service..svc.cluster.local",
	}
	for _, host := range rejected {
		if IsInternalServiceHost(host) {
			t.Errorf("IsInternalServiceHost(%q) = true, want false", host)
		}
	}
}
