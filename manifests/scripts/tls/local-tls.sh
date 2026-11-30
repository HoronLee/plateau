#!/usr/bin/env bash
set -Eeuo pipefail

usage() {
  cat <<'EOF'
Usage:
  local-tls.sh generate [--cert-dir DIR]
  local-tls.sh install  [--cert-dir DIR]
  local-tls.sh remove   [--cert-dir DIR]

Commands:
  generate  Idempotently generate local Root CA and *.plateau.localhost leaf certificate
  install   Generate certificates if missing and install local Root CA into OS trust store
  remove    Uninstall local Root CA from OS trust store and delete local certificate files
EOF
}

command_name="${1:-}"
if [[ -z "$command_name" || "$command_name" == "-h" || "$command_name" == "--help" ]]; then
  usage
  [[ -n "$command_name" ]] && exit 0 || exit 2
fi
shift

cert_dir="manifests/traefik/certs"
while (($# > 0)); do
  case "$1" in
    --cert-dir)
      [[ $# -ge 2 ]] || { echo "--cert-dir requires a value" >&2; exit 2; }
      cert_dir="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

command -v step >/dev/null 2>&1 || {
  echo "required command not found: step (run 'mise install' first)" >&2
  exit 127
}

ca_crt="${cert_dir}/root_ca.crt"
ca_key="${cert_dir}/root_ca.key"
leaf_crt="${cert_dir}/local-dev.crt"
leaf_key="${cert_dir}/local-dev.key"

generate_certs() {
  mkdir -p "$cert_dir"

  if [[ ! -s "$ca_crt" || ! -s "$ca_key" ]] || step certificate needs-renewal "$ca_crt" --expires-in 720h >/dev/null 2>&1; then
    step certificate create "Plateau Local Dev Root CA" \
      "$ca_crt" "$ca_key" \
      --profile root-ca \
      --no-password \
      --insecure \
      --not-after 87600h \
      --force
    chmod 0644 "$ca_crt"
    chmod 0600 "$ca_key"
  fi

  local need_leaf=0
  if [[ ! -s "$leaf_crt" || ! -s "$leaf_key" ]]; then
    need_leaf=1
  elif ! step certificate verify "$leaf_crt" --roots "$ca_crt" --host "iam.plateau.localhost" >/dev/null 2>&1; then
    need_leaf=1
  elif step certificate needs-renewal "$leaf_crt" --expires-in 720h >/dev/null 2>&1; then
    need_leaf=1
  fi

  if [[ "$need_leaf" -eq 1 ]]; then
    step certificate create "plateau.localhost" \
      "$leaf_crt" "$leaf_key" \
      --profile leaf \
      --ca "$ca_crt" \
      --ca-key "$ca_key" \
      --san "*.plateau.localhost" \
      --san "plateau.localhost" \
      --san "localhost" \
      --san "127.0.0.1" \
      --san "::1" \
      --no-password \
      --insecure \
      --not-after 8760h \
      --force
    chmod 0644 "$leaf_crt"
    chmod 0600 "$leaf_key"
  fi
}

install_ca() {
  generate_certs
  case "$(uname -s)" in
    Darwin)
      if security verify-cert -c "$leaf_crt" >/dev/null 2>&1; then
        echo "Plateau Local Dev Root CA is already trusted by macOS Keychain."
        return 0
      fi
      ;;
    Linux)
      if command -v openssl >/dev/null 2>&1 && openssl verify "$leaf_crt" >/dev/null 2>&1; then
        echo "Plateau Local Dev Root CA is already trusted by system CA bundle."
        return 0
      fi
      if [[ -d /nix/store && ! -w /etc/ssl/certs ]]; then
        echo "NixOS detected (read-only /etc/ssl/certs): add ${ca_crt} to security.pki.certificateFiles or export SSL_CERT_FILE=${ca_crt}." >&2
        return 0
      fi
      ;;
  esac
  step certificate install "$ca_crt"
}

remove_ca() {
  if [[ -s "$ca_crt" ]]; then
    if [[ "$(uname -s)" == "Linux" && -d /nix/store && ! -w /etc/ssl/certs ]]; then
      echo "NixOS detected (read-only /etc/ssl/certs): remove ${ca_crt} from security.pki.certificateFiles manually if configured." >&2
    else
      step certificate uninstall "$ca_crt"
    fi
  else
    echo "No local Root CA found at ${ca_crt}; skipping OS trust store uninstall."
  fi
  rm -f -- "$ca_crt" "$ca_key" "$leaf_crt" "$leaf_key"
}

case "$command_name" in
  generate) generate_certs ;;
  install)  install_ca ;;
  remove)   remove_ca ;;
  *)
    echo "unknown command: $command_name" >&2
    usage >&2
    exit 2
    ;;
esac
