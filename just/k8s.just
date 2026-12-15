import "settings.just"

K8S_MODULE_DIR := module_directory()
ROOT_DIR := clean(join(K8S_MODULE_DIR, ".."))
K8S_DIR := join(ROOT_DIR, "deploy/k8s")
VENDOR_DIR := join(K8S_DIR, "vendor")
CERT_MANAGER_VERSION := env("CERT_MANAGER_VERSION", "v1.21.3")
ENVOY_GATEWAY_VERSION := env("ENVOY_GATEWAY_VERSION", "v1.10.0")
KNATIVE_VERSION := env("KNATIVE_VERSION", "knative-v1.24.1")
CERT_MANAGER_URL := "https://github.com/cert-manager/cert-manager/releases/download/" + CERT_MANAGER_VERSION + "/cert-manager.yaml"
ENVOY_GATEWAY_URL := "https://github.com/envoyproxy/gateway/releases/download/" + ENVOY_GATEWAY_VERSION + "/install.yaml"
KNATIVE_SERVING_CRDS_URL := "https://github.com/knative/serving/releases/download/" + KNATIVE_VERSION + "/serving-crds.yaml"
KNATIVE_SERVING_CORE_URL := "https://github.com/knative/serving/releases/download/" + KNATIVE_VERSION + "/serving-core.yaml"
KNATIVE_NET_GATEWAY_API_URL := "https://github.com/knative-extensions/net-gateway-api/releases/download/" + KNATIVE_VERSION + "/net-gateway-api.yaml"

[unix]
vendor:
    @mkdir -p "{{ VENDOR_DIR }}"
    @curl -fsSL "{{ CERT_MANAGER_URL }}" -o "{{ join(VENDOR_DIR, "cert-manager.yaml") }}"
    @curl -fsSL "{{ ENVOY_GATEWAY_URL }}" -o "{{ join(VENDOR_DIR, "envoy-gateway.yaml") }}"
    @curl -fsSL "{{ KNATIVE_SERVING_CRDS_URL }}" -o "{{ join(VENDOR_DIR, "knative-serving-crds.yaml") }}"
    @curl -fsSL "{{ KNATIVE_SERVING_CORE_URL }}" -o "{{ join(VENDOR_DIR, "knative-serving-core.yaml") }}"
    @curl -fsSL "{{ KNATIVE_NET_GATEWAY_API_URL }}" -o "{{ join(VENDOR_DIR, "knative-net-gateway-api.yaml") }}"
    @echo "Vendored cert-manager {{ CERT_MANAGER_VERSION }}, envoy-gateway {{ ENVOY_GATEWAY_VERSION }}, and knative {{ KNATIVE_VERSION }}"

[windows]
vendor:
    @New-Item -ItemType Directory -Force -Path "{{ VENDOR_DIR }}" | Out-Null
    @Invoke-WebRequest -UseBasicParsing -Uri "{{ CERT_MANAGER_URL }}" -OutFile "{{ join(VENDOR_DIR, "cert-manager.yaml") }}"
    @Invoke-WebRequest -UseBasicParsing -Uri "{{ ENVOY_GATEWAY_URL }}" -OutFile "{{ join(VENDOR_DIR, "envoy-gateway.yaml") }}"
    @Invoke-WebRequest -UseBasicParsing -Uri "{{ KNATIVE_SERVING_CRDS_URL }}" -OutFile "{{ join(VENDOR_DIR, "knative-serving-crds.yaml") }}"
    @Invoke-WebRequest -UseBasicParsing -Uri "{{ KNATIVE_SERVING_CORE_URL }}" -OutFile "{{ join(VENDOR_DIR, "knative-serving-core.yaml") }}"
    @Invoke-WebRequest -UseBasicParsing -Uri "{{ KNATIVE_NET_GATEWAY_API_URL }}" -OutFile "{{ join(VENDOR_DIR, "knative-net-gateway-api.yaml") }}"
    @Write-Output "Vendored cert-manager {{ CERT_MANAGER_VERSION }}, envoy-gateway {{ ENVOY_GATEWAY_VERSION }}, and knative {{ KNATIVE_VERSION }}"

bootstrap:
    @kubectl apply --server-side -f "{{ join(VENDOR_DIR, "cert-manager.yaml") }}"
    @kubectl wait --timeout=2m -n cert-manager deployment/cert-manager deployment/cert-manager-cainjector deployment/cert-manager-webhook --for=condition=Available
    @kubectl apply --server-side -f "{{ join(VENDOR_DIR, "envoy-gateway.yaml") }}"
    @kubectl wait --timeout=2m -n envoy-gateway-system deployment/envoy-gateway --for=condition=Available
    @kubectl apply --server-side -f "{{ join(VENDOR_DIR, "knative-serving-crds.yaml") }}"
    @kubectl wait --timeout=2m crd/services.serving.knative.dev crd/configurations.serving.knative.dev crd/revisions.serving.knative.dev crd/routes.serving.knative.dev crd/ingresses.networking.internal.knative.dev --for=condition=Established
    @kubectl apply --server-side -f "{{ join(VENDOR_DIR, "knative-serving-core.yaml") }}"
    @kubectl wait --timeout=3m -n knative-serving --all deployments --for=condition=Available
    @kubectl apply --server-side -f "{{ join(VENDOR_DIR, "knative-net-gateway-api.yaml") }}"
    @kubectl wait --timeout=2m -n knative-serving deployment/net-gateway-api-controller deployment/net-gateway-api-webhook --for=condition=Available

apply overlay="local":
    @{{ if overlay == "local" { "kubectl apply -f '" + join(K8S_DIR, "apps/namespace.yaml") + "'" } else { "" } }}
    @{{ if overlay == "local" { "kubectl -n plateau create configmap otel-cluster --from-literal=uid=\"$(kubectl get ns kube-system -o jsonpath='{.metadata.uid}')\" --dry-run=client -o yaml | kubectl apply -f -" } else { "" } }}
    @kubectl apply -k "{{ join(K8S_DIR, "overlays", overlay) }}"

delete overlay="local":
    @kubectl delete --ignore-not-found -k "{{ join(K8S_DIR, "overlays", overlay) }}"

[unix]
validate:
    @kubectl kustomize "{{ join(K8S_DIR, "overlays/local") }}" >/dev/null
    @kubectl kustomize "{{ join(K8S_DIR, "overlays/prod") }}" >/dev/null

[windows]
validate:
    @kubectl kustomize "{{ join(K8S_DIR, "overlays/local") }}" | Out-Null
    @if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    @kubectl kustomize "{{ join(K8S_DIR, "overlays/prod") }}" | Out-Null
    @if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

[unix]
trust-ca:
    #!/usr/bin/env bash
    set -euo pipefail
    tmp_ca="$(mktemp "${TMPDIR:-/tmp}/plateau-local-root-ca.XXXXXX.crt")"
    trap 'rm -f "$tmp_ca"' EXIT
    kubectl -n plateau get secret plateau-local-root-ca -o jsonpath='{.data.ca\.crt}' | base64 -d >"$tmp_ca"
    if [ ! -s "$tmp_ca" ]; then
        echo "plateau-local-root-ca ca.crt is empty; ensure cert-manager has issued the certificate first." >&2
        exit 1
    fi
    case "$(uname -s)" in
        Darwin)
            sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain "$tmp_ca"
            echo "Trusted Plateau Local Root CA in macOS System Keychain."
            ;;
        Linux)
            if command -v update-ca-certificates >/dev/null 2>&1; then
                sudo cp "$tmp_ca" /usr/local/share/ca-certificates/plateau-local-root-ca.crt
                sudo update-ca-certificates
            elif command -v update-ca-trust >/dev/null 2>&1; then
                sudo cp "$tmp_ca" /etc/pki/ca-trust/source/anchors/plateau-local-root-ca.crt
                sudo update-ca-trust
            else
                echo "Unsupported Linux CA tool; import $tmp_ca manually." >&2
                exit 1
            fi
            echo "Trusted Plateau Local Root CA in Linux system trust store."
            ;;
        *)
            echo "Unsupported OS $(uname -s); import $tmp_ca manually." >&2
            exit 1
            ;;
    esac

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
trust-ca:
    $ErrorActionPreference = "Stop"
    $b64 = kubectl -n plateau get secret plateau-local-root-ca -o jsonpath='{.data.ca\.crt}'
    if ([string]::IsNullOrWhiteSpace($b64)) {
        Write-Error "plateau-local-root-ca ca.crt is empty; ensure cert-manager has issued the certificate first."
        exit 1
    }
    $tmpCa = Join-Path ([System.IO.Path]::GetTempPath()) "plateau-local-root-ca.crt"
    try {
        [System.IO.File]::WriteAllBytes($tmpCa, [System.Convert]::FromBase64String($b64))
        certutil -user -addstore Root $tmpCa | Out-Null
        Write-Output "Trusted Plateau Local Root CA in Windows User Root store."
    } finally {
        Remove-Item -Force -ErrorAction SilentlyContinue $tmpCa
    }
