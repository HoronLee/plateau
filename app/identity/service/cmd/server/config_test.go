package main

import (
	"strings"
	"testing"
	"time"

	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	mailpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/mail/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	sessionpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/session/v1"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security/session"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/Servora-Kit/servora/core/bootstrap/config"
	"github.com/alexedwards/scs/v2/memstore"
)

func TestDevelopmentConfigScan(t *testing.T) {
	for _, environment := range []string{"local", "docker"} {
		t.Run(environment, func(t *testing.T) {
			t.Setenv("IDENTITY_ADMIN_CLIENT_SECRET", "admin-secret-at-least-32-bytes")
			t.Setenv("IDENTITY_CAP_SIGNING_SECRET", "cap-signing-secret-at-least-32-bytes")
			t.Setenv("IDENTITY_BOOTSTRAP_USER_EMAIL", "seed@example.com")
			t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
			t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")
			bc, loaded, err := config.LoadBootstrap("../../configs/"+environment, "identity.service", false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = loaded.Close() })
			identityCfg, oidcCfg, httpSession, openFGA := new(identityconf.Identity), new(identityconf.OIDC), new(sessionpb.Session), new(openfgapb.OpenFGA)
			kafkaCfg, auditCfg, mailCfg := new(kafkapb.Kafka), new(auditpb.AuditEmitter), new(mailpb.Mail)
			if err := bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, identityCfg, oidcCfg, httpSession, openFGA, kafkaCfg, auditCfg, mailCfg); err != nil {
				t.Fatal(err)
			}
			if mailCfg.GetSmtp().GetPort() <= 0 {
				t.Fatalf("Mail SMTP 配置段未加载: %+v", mailCfg)
			}
			if environment == "docker" {
				if mailCfg.GetSmtp().GetPort() != 587 || !mailCfg.GetSmtp().GetTls() {
					t.Fatalf("docker mail.yaml 默认端口/TLS 未展开: port=%d tls=%v", mailCfg.GetSmtp().GetPort(), mailCfg.GetSmtp().GetTls())
				}
				for _, tag := range bc.GetRegistry().GetConsul().GetTags() {
					if strings.Contains(tag, "${") {
						t.Fatalf("docker bootstrap.yaml consul tag 未展开占位符: %q", tag)
					}
				}
			}
			store := memstore.NewWithCleanupInterval(0)
			manager, err := session.New(httpSession, store)
			if err != nil {
				t.Fatal(err)
			}
			if manager.Lifetime != 30*24*time.Hour || manager.IdleTimeout != 7*24*time.Hour || !manager.Cookie.Secure || !manager.Cookie.HttpOnly {
				t.Fatal("session configuration/defaults did not load")
			}
			if oidcCfg.GetServiceAccessTokenTtl().AsDuration() != 5*time.Minute || identityCfg.GetBootstrapUserEmail() != "seed@example.com" || oidcCfg.GetIssuer() != bc.GetApp().GetExternalUrl() {
				t.Fatal("identity configuration/defaults disagree")
			}
			if openFGA.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" || openFGA.GetStoreName() != "plateau" || openFGA.GetApiUrl() == "" {
				t.Fatal("OpenFGA 配置段未加载")
			}
			if len(kafkaCfg.GetBrokers()) == 0 || kafkaCfg.GetClientId() != "identity.service" {
				t.Fatalf("Kafka 配置段未加载: %+v", kafkaCfg)
			}
			if !auditCfg.GetEnabled() || auditCfg.GetBackend() != "kafka" || auditCfg.GetTopic() != "plateau.audit.events" {
				t.Fatalf("AuditEmitter 配置段未加载: %+v", auditCfg)
			}
			if len(oidcCfg.GetClients()) == 0 || len(oidcCfg.GetClients()[0].GetAudiences()) != 2 {
				t.Fatalf("OIDC admin 客户端双受众未加载: %+v", oidcCfg.GetClients())
			}
			if len(oidcCfg.GetAllowedResources()) == 0 || !strings.HasSuffix(oidcCfg.GetAllowedResources()[0], "/mcp") || !oidcCfg.GetCimdEnabled() {
				t.Fatalf("OIDC MCP allowed_resources / cimd_enabled 未加载: %+v", oidcCfg)
			}
		})
	}
}

func TestDockerConfigAllowsStoreNameDiscoveryWithoutStoreID(t *testing.T) {
	t.Setenv("IDENTITY_ADMIN_CLIENT_SECRET", "admin-secret-at-least-32-bytes")
	t.Setenv("IDENTITY_CAP_SIGNING_SECRET", "cap-signing-secret-at-least-32-bytes")
	t.Setenv("IDENTITY_BOOTSTRAP_USER_EMAIL", "seed@example.com")
	t.Setenv("FGA_STORE_ID", "")
	t.Setenv("FGA_MODEL_ID", "")

	bc, loaded, err := config.LoadBootstrap("../../configs/docker", "identity.service", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loaded.Close() })

	openFGA := new(openfgapb.OpenFGA)
	if err := bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, openFGA); err != nil {
		t.Fatal(err)
	}
	if openFGA.GetStoreId() != "" || openFGA.GetModelId() != "" || openFGA.GetStoreName() != "plateau" {
		t.Fatalf("expected empty store/model IDs with store_name=plateau, got %+v", openFGA)
	}
}
