package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	devopsconf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/devops/service/internal/zotauth"
	"github.com/HoronLee/plateau/security/keyfile"
	svrconfig "github.com/Servora-Kit/servora/config"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
)

const toolName = "devops.keygen"

func main() {
	if err := execute(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "keygen: %v\n", err)
		os.Exit(1)
	}
}

func execute(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet(toolName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		confPath       string
		signingKeyPath string
		certPath       string
		force          bool
	)
	fs.StringVar(&confPath, "conf", "./configs/", "config path, eg: -conf ./configs/")
	fs.StringVar(&signingKeyPath, "signing-key", "", "explicit Zot token RSA signing key PEM path (overrides -conf)")
	fs.StringVar(&certPath, "cert", "", "explicit Zot token X.509 certificate PEM path (overrides -conf)")
	fs.BoolVar(&force, "force", false, "force rotation/overwrite of existing Zot token keypair")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	signingKeyPath = strings.TrimSpace(signingKeyPath)
	certPath = strings.TrimSpace(certPath)
	if signingKeyPath == "" || certPath == "" {
		resolvedKey, resolvedCert, err := resolvePathsFromConfig(confPath)
		if err != nil {
			return err
		}
		if signingKeyPath == "" {
			signingKeyPath = resolvedKey
		}
		if certPath == "" {
			certPath = resolvedCert
		}
	}

	created, kid, err := ensureKeypair(signingKeyPath, certPath, force)
	if err != nil {
		return err
	}
	if created {
		_, _ = fmt.Fprintf(stdout, "Zot token keypair generated: %s, %s (kid=%s)\n", signingKeyPath, certPath, kid)
	} else {
		_, _ = fmt.Fprintf(stdout, "Zot token keypair skip (valid): %s, %s (kid=%s)\n", signingKeyPath, certPath, kid)
	}
	return nil
}

func resolvePathsFromConfig(confPath string) (string, string, error) {
	cfg, err := svrconfig.Load(confPath)
	if err != nil {
		return "", "", fmt.Errorf("load config %q: %w", confPath, err)
	}
	defer func() { _ = cfg.Close() }()

	rawCfg := &devopsconf.Devops{}
	if err := svrconfig.Scan(cfg, rawCfg); err != nil {
		return "", "", fmt.Errorf("scan DevOps config from %q: %w", confPath, err)
	}
	normCfg, err := biz.NormalizeConfig(rawCfg)
	if err != nil {
		return "", "", fmt.Errorf("normalize DevOps config from %q: %w", confPath, err)
	}
	keyPath := strings.TrimSpace(normCfg.GetZotToken().GetSigningKeyPath())
	certPath := strings.TrimSpace(normCfg.GetZotToken().GetCertPath())
	if keyPath == "" {
		return "", "", fmt.Errorf("zot_token.signing_key_path is empty in %q", confPath)
	}
	if certPath == "" {
		return "", "", fmt.Errorf("zot_token.cert_path is empty in %q", confPath)
	}
	return keyPath, certPath, nil
}

func ensureKeypair(keyPath, certPath string, force bool) (bool, string, error) {
	keyExists, err := checkTargetFile(keyPath, "Zot signing key")
	if err != nil {
		return false, "", err
	}
	certExists, err := checkTargetFile(certPath, "Zot certificate")
	if err != nil {
		return false, "", err
	}

	if !force && (keyExists || certExists) {
		if !keyExists || !certExists {
			return false, "", fmt.Errorf("incomplete Zot token keypair (%s exists=%t, %s exists=%t); use -force to regenerate", keyPath, keyExists, certPath, certExists)
		}
		signer, loadErr := zotauth.LoadSignerFromFiles(keyPath, certPath, "https://registry.plateau.localhost", "zot", 5*time.Minute)
		if loadErr != nil {
			return false, "", fmt.Errorf("existing Zot token keypair is invalid (use -force to overwrite): %w", loadErr)
		}
		return false, signer.KID(), nil
	}

	priv, keyPEM, err := keyfile.GenerateRSAPKCS8PEM(2048)
	if err != nil {
		return false, "", err
	}
	certPEM, err := generateSelfSignedCertPEM(priv)
	if err != nil {
		return false, "", err
	}

	kid, err := keyfile.WriteAtomic(keyPath, 0o600, keyPEM, func(candidate string) (string, error) {
		raw, readErr := os.ReadFile(candidate)
		if readErr != nil {
			return "", readErr
		}
		s, signerErr := securityjwt.NewSigner(raw)
		if signerErr != nil {
			return "", signerErr
		}
		return s.KID(), nil
	})
	if err != nil {
		return false, "", err
	}
	if _, err := keyfile.WriteAtomic(certPath, 0o644, certPEM, func(candidate string) (string, error) {
		_, verifyErr := zotauth.LoadSignerFromFiles(keyPath, candidate, "https://registry.plateau.localhost", "zot", 5*time.Minute)
		return "", verifyErr
	}); err != nil {
		return false, "", err
	}
	return true, kid, nil
}

func checkTargetFile(path, label string) (bool, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return false, fmt.Errorf("%s path is empty", label)
	}
	info, err := os.Stat(path)
	if err == nil {
		if info.IsDir() {
			return false, fmt.Errorf("%s path %q is a directory", label, path)
		}
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("stat %s: %w", label, err)
}

func generateSelfSignedCertPEM(priv *rsa.PrivateKey) ([]byte, error) {
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, fmt.Errorf("generate certificate serial: %w", err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "plateau-zot-token-signer",
			Organization: []string{"Plateau"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, fmt.Errorf("create certificate: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes}), nil
}
