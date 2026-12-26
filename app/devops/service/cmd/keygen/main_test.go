package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
)

func TestKeygenGenerateIdempotentCorruptAndForceRotate(t *testing.T) {
	dir := t.TempDir()
	secretsDir := filepath.Join(dir, "secrets")
	keyPath := filepath.Join(secretsDir, "zot-token.key")
	certPath := filepath.Join(secretsDir, "zot-token.crt")

	var out bytes.Buffer
	if err := execute([]string{"-signing-key", keyPath, "-cert", certPath}, &out, io.Discard); err != nil {
		t.Fatalf("first execute failed: %v", err)
	}
	if !strings.Contains(out.String(), "Zot token keypair generated:") {
		t.Fatalf("unexpected first output: %q", out.String())
	}

	keyBytes1, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	certBytes1, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read cert: %v", err)
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(secretsDir)
		if err != nil {
			t.Fatalf("stat dir: %v", err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Errorf("secrets dir perm = %04o; want 0700", perm)
		}
		keyInfo, err := os.Stat(keyPath)
		if err != nil {
			t.Fatalf("stat key: %v", err)
		}
		if perm := keyInfo.Mode().Perm(); perm != 0o600 {
			t.Errorf("key perm = %04o; want 0600", perm)
		}
		certInfo, err := os.Stat(certPath)
		if err != nil {
			t.Fatalf("stat cert: %v", err)
		}
		if perm := certInfo.Mode().Perm(); perm != 0o644 {
			t.Errorf("cert perm = %04o; want 0644", perm)
		}
	}

	signer1, err := biz.LoadOCITokenSignerFromFiles(keyPath, certPath, "https://registry.plateau.localhost", "zot", 5*time.Minute)
	if err != nil {
		t.Fatalf("LoadSignerFromFiles failed: %v", err)
	}

	// Second execution without -force must skip and keep identical bytes.
	out.Reset()
	if err := execute([]string{"-signing-key", keyPath, "-cert", certPath}, &out, io.Discard); err != nil {
		t.Fatalf("second execute failed: %v", err)
	}
	if !strings.Contains(out.String(), "Zot token keypair skip (valid):") {
		t.Fatalf("unexpected second output: %q", out.String())
	}
	keyBytes2, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key after skip: %v", err)
	}
	certBytes2, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read cert after skip: %v", err)
	}
	if !bytes.Equal(keyBytes1, keyBytes2) || !bytes.Equal(certBytes1, certBytes2) {
		t.Fatal("idempotent run modified existing valid keypair")
	}

	// Corrupted cert without -force must fail without overwriting.
	corruptCert := []byte("corrupt-cert-content")
	if err := os.WriteFile(certPath, corruptCert, 0o644); err != nil {
		t.Fatalf("write corrupt cert: %v", err)
	}
	out.Reset()
	if err := execute([]string{"-signing-key", keyPath, "-cert", certPath}, &out, io.Discard); err == nil {
		t.Fatal("expected error for corrupted cert without -force")
	}
	afterCorrupt, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read cert after failed run: %v", err)
	}
	if !bytes.Equal(corruptCert, afterCorrupt) {
		t.Fatal("failed run overwrote corrupted cert without -force")
	}

	// Single missing file without -force must also fail rather than silently overwriting.
	if err := os.Remove(certPath); err != nil {
		t.Fatalf("remove cert: %v", err)
	}
	if err := execute([]string{"-signing-key", keyPath, "-cert", certPath}, &out, io.Discard); err == nil {
		t.Fatal("expected error when only private key exists without -force")
	}

	// -force rotates both files and produces a new KID.
	out.Reset()
	if err := execute([]string{"-signing-key", keyPath, "-cert", certPath, "-force"}, &out, io.Discard); err != nil {
		t.Fatalf("force rotate failed: %v", err)
	}
	signer2, err := biz.LoadOCITokenSignerFromFiles(keyPath, certPath, "https://registry.plateau.localhost", "zot", 5*time.Minute)
	if err != nil {
		t.Fatalf("LoadSignerFromFiles after rotate failed: %v", err)
	}
	if signer2.KID() == signer1.KID() {
		t.Fatal("force rotation produced identical KID")
	}
}

func TestKeygenResolveFromConfAndEnvOverride(t *testing.T) {
	confDir := t.TempDir()
	defaultKey := filepath.Join(confDir, "secrets", "zot-token.key")
	defaultCert := filepath.Join(confDir, "secrets", "zot-token.crt")
	envCert := filepath.Join(confDir, "override", "zot-env.crt")

	devopsYAML := fmt.Sprintf(`devops:
  zot_token:
    signing_key_path: %q
    cert_path: "${TEST_ZOT_CERT_PATH:%s}"
`, defaultKey, filepath.ToSlash(defaultCert))

	if err := os.WriteFile(filepath.Join(confDir, "devops.yaml"), []byte(devopsYAML), 0o600); err != nil {
		t.Fatalf("write devops.yaml: %v", err)
	}

	t.Setenv("TEST_ZOT_CERT_PATH", envCert)

	var out bytes.Buffer
	if err := execute([]string{"-conf", confDir}, &out, io.Discard); err != nil {
		t.Fatalf("execute -conf failed: %v", err)
	}
	if _, err := os.Stat(defaultKey); err != nil {
		t.Fatalf("expected signing key at %s: %v", defaultKey, err)
	}
	if _, err := os.Stat(envCert); err != nil {
		t.Fatalf("expected env-overridden cert at %s: %v", envCert, err)
	}
	if _, err := os.Stat(defaultCert); !os.IsNotExist(err) {
		t.Fatalf("default cert path %s should not have been created when overridden", defaultCert)
	}
}

func TestKeygenRejectsUnexpectedArgsAndPrintsHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := execute([]string{"force"}, &out, &errOut); err == nil {
		t.Fatal("expected error for unexpected positional argument")
	}

	out.Reset()
	errOut.Reset()
	err := execute([]string{"-h"}, &out, &errOut)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("execute(-h) error = %v; want flag.ErrHelp", err)
	}
	if !strings.Contains(errOut.String(), "-force") || !strings.Contains(errOut.String(), `(default "./configs/")`) {
		t.Fatalf("expected usage output with ./configs/ default on stderr, got: %q", errOut.String())
	}
}
