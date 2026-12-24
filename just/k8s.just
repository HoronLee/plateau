import "settings.just"

K8S_MODULE_DIR := module_directory()
ROOT_DIR := clean(join(K8S_MODULE_DIR, ".."))
K8S_DIR := join(ROOT_DIR, "deploy/k8s")
VENDOR_DIR := join(K8S_DIR, "vendor")
CERT_MANAGER_VERSION := env("CERT_MANAGER_VERSION", "v1.21.3")
ENVOY_GATEWAY_VERSION := env("ENVOY_GATEWAY_VERSION", "v1.10.0")
KNATIVE_OPERATOR_VERSION := env("KNATIVE_OPERATOR_VERSION", "knative-v1.24.2")
TEKTON_OPERATOR_VERSION := env("TEKTON_OPERATOR_VERSION", "v0.78.6")
TEKTON_PAC_VERSION := env("TEKTON_PAC_VERSION", "v0.55.0")
TEKTON_GIT_CLONE_VERSION := env("TEKTON_GIT_CLONE_VERSION", "v1.7.1")
ARGOCD_OPERATOR_VERSION := env("ARGOCD_OPERATOR_VERSION", "v0.18.0")
FORGEJO_CHART_VERSION := env("FORGEJO_CHART_VERSION", "17.3.4")
ZOT_CHART_VERSION := env("ZOT_CHART_VERSION", "0.2.2")
TRUST_MANAGER_CHART_VERSION := env("TRUST_MANAGER_CHART_VERSION", "v0.26.0")
CERT_MANAGER_URL := "https://github.com/cert-manager/cert-manager/releases/download/" + CERT_MANAGER_VERSION + "/cert-manager.yaml"
ENVOY_GATEWAY_URL := "https://github.com/envoyproxy/gateway/releases/download/" + ENVOY_GATEWAY_VERSION + "/install.yaml"
KNATIVE_OPERATOR_URL := "https://github.com/knative/operator/releases/download/" + KNATIVE_OPERATOR_VERSION + "/operator.yaml"
TEKTON_OPERATOR_URL := "https://github.com/tektoncd/operator/releases/download/" + TEKTON_OPERATOR_VERSION + "/release.yaml"
TEKTON_PAC_URL := "https://github.com/tektoncd/pipelines-as-code/releases/download/" + TEKTON_PAC_VERSION + "/release.k8s.yaml"
TEKTON_GIT_CLONE_URL := "https://raw.githubusercontent.com/tektoncd-catalog/git-clone/" + TEKTON_GIT_CLONE_VERSION + "/task/git-clone/git-clone.yaml"
ARGOCD_OPERATOR_KUSTOMIZE := "https://github.com/argoproj-labs/argocd-operator//config/default?ref=" + ARGOCD_OPERATOR_VERSION
FORGEJO_CHART_OCI := "oci://code.forgejo.org/forgejo-helm/forgejo"
ZOT_CHART_URL := "https://github.com/project-zot/helm-charts/releases/download/zot-" + ZOT_CHART_VERSION + "/zot-" + ZOT_CHART_VERSION + ".tgz"
TRUST_MANAGER_CHART_OCI := "oci://quay.io/jetstack/charts/trust-manager"

[unix]
vendor:
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p "{{ VENDOR_DIR }}/forgejo" "{{ VENDOR_DIR }}/zot" "{{ VENDOR_DIR }}/tekton/tasks" "{{ VENDOR_DIR }}/argocd"
    tmp_zot="$(mktemp "${TMPDIR:-/tmp}/zot-chart.XXXXXX.tgz")"
    trap 'rm -f "$tmp_zot"' EXIT
    curl -fsSL "{{ CERT_MANAGER_URL }}" -o "{{ join(VENDOR_DIR, "cert-manager.yaml") }}"
    curl -fsSL "{{ ENVOY_GATEWAY_URL }}" -o "{{ join(VENDOR_DIR, "envoy-gateway.yaml") }}"
    helm template trust-manager "{{ TRUST_MANAGER_CHART_OCI }}" --version "{{ TRUST_MANAGER_CHART_VERSION }}" -n cert-manager --include-crds --set app.trust.namespace=plateau --set defaultPackage.enabled=false > "{{ join(VENDOR_DIR, "trust-manager.yaml") }}"
    curl -fsSL "{{ KNATIVE_OPERATOR_URL }}" | grep -v '^rules: \[\] # Rules are automatically filled in by the controller manager\.$' > "{{ join(VENDOR_DIR, "knative-operator.yaml") }}"
    curl -fsSL "{{ TEKTON_OPERATOR_URL }}" -o "{{ join(VENDOR_DIR, "tekton/operator.yaml") }}"
    curl -fsSL "{{ TEKTON_PAC_URL }}" -o "{{ join(VENDOR_DIR, "tekton/pac.yaml") }}"
    curl -fsSL "{{ TEKTON_GIT_CLONE_URL }}" -o "{{ join(VENDOR_DIR, "tekton/tasks/git-clone.yaml") }}"
    printf 'apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - pac.yaml\n' > "{{ join(VENDOR_DIR, "tekton/kustomization.yaml") }}"
    printf 'apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nnamespace: plateau\nresources:\n  - git-clone.yaml\n' > "{{ join(VENDOR_DIR, "tekton/tasks/kustomization.yaml") }}"
    kubectl kustomize "{{ ARGOCD_OPERATOR_KUSTOMIZE }}" \
        | awk '/^  conversion:$/{skip=1; next} skip && /^  group: argoproj\.io$/{skip=0} !skip' \
        | sed -E 's|quay\.io/argoprojlabs/argocd-operator@sha256:[0-9a-f]+|quay.io/argoprojlabs/argocd-operator:{{ ARGOCD_OPERATOR_VERSION }}|g' \
        > "{{ join(VENDOR_DIR, "argocd/operator.yaml") }}"
    printf 'apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - operator.yaml\n' > "{{ join(VENDOR_DIR, "argocd/kustomization.yaml") }}"
    helm template forgejo "{{ FORGEJO_CHART_OCI }}" --version "{{ FORGEJO_CHART_VERSION }}" -n plateau -f "{{ join(K8S_DIR, "devops/forgejo-values.yaml") }}" > "{{ join(VENDOR_DIR, "forgejo/install.yaml") }}"
    printf 'apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - install.yaml\n' > "{{ join(VENDOR_DIR, "forgejo/kustomization.yaml") }}"
    curl -fsSL "{{ ZOT_CHART_URL }}" -o "$tmp_zot"
    helm template zot "$tmp_zot" -n plateau -f "{{ join(K8S_DIR, "devops/zot-values.yaml") }}" > "{{ join(VENDOR_DIR, "zot/install.yaml") }}"
    printf 'apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - install.yaml\n' > "{{ join(VENDOR_DIR, "zot/kustomization.yaml") }}"
    echo "Vendored cert-manager {{ CERT_MANAGER_VERSION }}, trust-manager {{ TRUST_MANAGER_CHART_VERSION }}, envoy-gateway {{ ENVOY_GATEWAY_VERSION }}, knative-operator {{ KNATIVE_OPERATOR_VERSION }}, tekton-operator {{ TEKTON_OPERATOR_VERSION }}, tekton-pac {{ TEKTON_PAC_VERSION }}, tekton-git-clone {{ TEKTON_GIT_CLONE_VERSION }}, argocd-operator {{ ARGOCD_OPERATOR_VERSION }}, forgejo chart {{ FORGEJO_CHART_VERSION }}, and zot chart {{ ZOT_CHART_VERSION }}"

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
vendor:
    $ErrorActionPreference = "Stop"
    New-Item -ItemType Directory -Force -Path "{{ join(VENDOR_DIR, "forgejo") }}", "{{ join(VENDOR_DIR, "zot") }}", "{{ join(VENDOR_DIR, "tekton/tasks") }}", "{{ join(VENDOR_DIR, "argocd") }}" | Out-Null
    $tmpZot = Join-Path ([System.IO.Path]::GetTempPath()) "zot-chart.tgz"
    $kustom = "apiVersion: kustomize.config.k8s.io/v1beta1`nkind: Kustomization`nresources:`n  - install.yaml`n"
    $tektonKustom = "apiVersion: kustomize.config.k8s.io/v1beta1`nkind: Kustomization`nresources:`n  - pac.yaml`n"
    $tektonTasksKustom = "apiVersion: kustomize.config.k8s.io/v1beta1`nkind: Kustomization`nnamespace: plateau`nresources:`n  - git-clone.yaml`n"
    $argocdKustom = "apiVersion: kustomize.config.k8s.io/v1beta1`nkind: Kustomization`nresources:`n  - operator.yaml`n"
    try {
        Invoke-WebRequest -UseBasicParsing -Uri "{{ CERT_MANAGER_URL }}" -OutFile "{{ join(VENDOR_DIR, "cert-manager.yaml") }}"
        Invoke-WebRequest -UseBasicParsing -Uri "{{ ENVOY_GATEWAY_URL }}" -OutFile "{{ join(VENDOR_DIR, "envoy-gateway.yaml") }}"
        helm template trust-manager "{{ TRUST_MANAGER_CHART_OCI }}" --version "{{ TRUST_MANAGER_CHART_VERSION }}" -n cert-manager --include-crds --set app.trust.namespace=plateau --set defaultPackage.enabled=false | Set-Content -Encoding utf8 "{{ join(VENDOR_DIR, "trust-manager.yaml") }}"
        (Invoke-WebRequest -UseBasicParsing -Uri "{{ KNATIVE_OPERATOR_URL }}").Content -split "`n" | Where-Object { $_ -notmatch '^rules: \[\] # Rules are automatically filled in by the controller manager\.\r?$' } | Set-Content -NoNewline:$false -Encoding utf8 "{{ join(VENDOR_DIR, "knative-operator.yaml") }}"
        Invoke-WebRequest -UseBasicParsing -Uri "{{ TEKTON_OPERATOR_URL }}" -OutFile "{{ join(VENDOR_DIR, "tekton/operator.yaml") }}"
        Invoke-WebRequest -UseBasicParsing -Uri "{{ TEKTON_PAC_URL }}" -OutFile "{{ join(VENDOR_DIR, "tekton/pac.yaml") }}"
        Invoke-WebRequest -UseBasicParsing -Uri "{{ TEKTON_GIT_CLONE_URL }}" -OutFile "{{ join(VENDOR_DIR, "tekton/tasks/git-clone.yaml") }}"
        Set-Content -NoNewline -Encoding utf8 "{{ join(VENDOR_DIR, "tekton/kustomization.yaml") }}" $tektonKustom
        Set-Content -NoNewline -Encoding utf8 "{{ join(VENDOR_DIR, "tekton/tasks/kustomization.yaml") }}" $tektonTasksKustom
        $argoRaw = (kubectl kustomize "{{ ARGOCD_OPERATOR_KUSTOMIZE }}") -join "`n"
        $argoClean = ($argoRaw -replace '(?ms)^  conversion:\r?\n.*?(?=^  group: argoproj\.io\r?$)', '') -replace 'quay\.io/argoprojlabs/argocd-operator@sha256:[0-9a-f]+', 'quay.io/argoprojlabs/argocd-operator:{{ ARGOCD_OPERATOR_VERSION }}'
        Set-Content -Encoding utf8 "{{ join(VENDOR_DIR, "argocd/operator.yaml") }}" $argoClean
        Set-Content -NoNewline -Encoding utf8 "{{ join(VENDOR_DIR, "argocd/kustomization.yaml") }}" $argocdKustom
        helm template forgejo "{{ FORGEJO_CHART_OCI }}" --version "{{ FORGEJO_CHART_VERSION }}" -n plateau -f "{{ join(K8S_DIR, "devops/forgejo-values.yaml") }}" | Set-Content -Encoding utf8 "{{ join(VENDOR_DIR, "forgejo/install.yaml") }}"
        Set-Content -NoNewline -Encoding utf8 "{{ join(VENDOR_DIR, "forgejo/kustomization.yaml") }}" $kustom
        Invoke-WebRequest -UseBasicParsing -Uri "{{ ZOT_CHART_URL }}" -OutFile $tmpZot
        helm template zot $tmpZot -n plateau -f "{{ join(K8S_DIR, "devops/zot-values.yaml") }}" | Set-Content -Encoding utf8 "{{ join(VENDOR_DIR, "zot/install.yaml") }}"
        Set-Content -NoNewline -Encoding utf8 "{{ join(VENDOR_DIR, "zot/kustomization.yaml") }}" $kustom
        Write-Output "Vendored cert-manager {{ CERT_MANAGER_VERSION }}, trust-manager {{ TRUST_MANAGER_CHART_VERSION }}, envoy-gateway {{ ENVOY_GATEWAY_VERSION }}, knative-operator {{ KNATIVE_OPERATOR_VERSION }}, tekton-operator {{ TEKTON_OPERATOR_VERSION }}, tekton-pac {{ TEKTON_PAC_VERSION }}, tekton-git-clone {{ TEKTON_GIT_CLONE_VERSION }}, argocd-operator {{ ARGOCD_OPERATOR_VERSION }}, forgejo chart {{ FORGEJO_CHART_VERSION }}, and zot chart {{ ZOT_CHART_VERSION }}"
    } finally {
        Remove-Item -Force -ErrorAction SilentlyContinue $tmpZot
    }

[unix]
bootstrap overlay="local":
    #!/usr/bin/env bash
    set -euo pipefail
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "cert-manager.yaml") }}"
    kubectl wait --timeout=2m -n cert-manager deployment/cert-manager deployment/cert-manager-cainjector deployment/cert-manager-webhook --for=condition=Available
    kubectl apply --server-side -f "{{ join(K8S_DIR, "apps/namespace.yaml") }}"
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "trust-manager.yaml") }}"
    kubectl wait --timeout=2m -n cert-manager deployment/trust-manager --for=condition=Available
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "envoy-gateway.yaml") }}"
    kubectl wait --timeout=2m -n envoy-gateway-system deployment/envoy-gateway --for=condition=Available
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "knative-operator.yaml") }}"
    kubectl wait --timeout=2m crd/knativeservings.operator.knative.dev --for=condition=Established
    kubectl wait --timeout=2m -n knative-operator deployment/knative-operator deployment/operator-webhook --for=condition=Available
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "tekton/operator.yaml") }}"
    kubectl -n tekton-operator create configmap tekton-config-defaults --from-literal=AUTOINSTALL_COMPONENTS=false --from-literal=DEFAULT_TARGET_NAMESPACE=tekton-pipelines --dry-run=client -o yaml | kubectl apply --server-side --force-conflicts -f -
    kubectl wait --timeout=2m crd/tektonconfigs.operator.tekton.dev --for=condition=Established
    kubectl wait --timeout=2m -n tekton-operator deployment/tekton-operator deployment/tekton-operator-webhook --for=condition=Available
    if [ "{{ overlay }}" = "local" ]; then
        for ns in knative-serving tekton-pipelines pipelines-as-code argocd; do
            kubectl create namespace "$ns" --dry-run=client -o yaml | kubectl apply --server-side -f -
        done
        kubectl label namespace plateau knative-serving pipelines-as-code argocd plateau.dev/managed-by=plateau --overwrite
        kubectl apply --server-side -f "{{ join(K8S_DIR, "overlays/local/tls.yaml") }}"
        kubectl wait --timeout=2m -n plateau certificate/plateau-local-root-ca --for=condition=Ready
        kubectl wait --timeout=2m bundle/plateau-local-root-ca --for=condition=Synced
        kubectl -n tekton-pipelines create secret generic tekton-results-postgres \
            --from-literal=POSTGRES_USER=postgres \
            --from-literal=POSTGRES_PASSWORD=postgres \
            --dry-run=client -o yaml | kubectl apply --server-side -f -
        kubectl -n tekton-pipelines create secret generic tekton-results-s3 \
            --from-literal=S3_BUCKET_NAME=tekton-results \
            --from-literal=S3_ENDPOINT=http://rustfs.plateau.svc.cluster.local:9000 \
            --from-literal=S3_HOSTNAME_IMMUTABLE=true \
            --from-literal=S3_REGION=us-east-1 \
            --from-literal=S3_ACCESS_KEY_ID=rustfsplateau \
            --from-literal=S3_SECRET_ACCESS_KEY=rustfsplateau \
            --dry-run=client -o yaml | kubectl apply --server-side -f -
    fi
    kubectl apply --server-side --force-conflicts -k "{{ join(K8S_DIR, "operators/overlays", overlay) }}"
    if [ "{{ overlay }}" = "local" ]; then
        kubectl -n kube-system rollout restart deployment/coredns
        kubectl -n kube-system rollout status deployment/coredns --timeout=1m
    fi
    kubectl wait --timeout=5m -n knative-serving knativeserving/knative-serving --for=condition=Ready
    kubectl wait --timeout=5m tektonconfig/config --for=condition=Ready
    kubectl wait --timeout=3m -n pipelines-as-code deployment/pipelines-as-code-controller deployment/pipelines-as-code-watcher deployment/pipelines-as-code-webhook --for=condition=Available
    kubectl wait --timeout=3m -n argocd-operator-system deployment/argocd-operator-controller-manager --for=condition=Available

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
bootstrap overlay="local":
    $ErrorActionPreference = "Stop"
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "cert-manager.yaml") }}"
    kubectl wait --timeout=2m -n cert-manager deployment/cert-manager deployment/cert-manager-cainjector deployment/cert-manager-webhook --for=condition=Available
    kubectl apply --server-side -f "{{ join(K8S_DIR, "apps/namespace.yaml") }}"
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "trust-manager.yaml") }}"
    kubectl wait --timeout=2m -n cert-manager deployment/trust-manager --for=condition=Available
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "envoy-gateway.yaml") }}"
    kubectl wait --timeout=2m -n envoy-gateway-system deployment/envoy-gateway --for=condition=Available
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "knative-operator.yaml") }}"
    kubectl wait --timeout=2m crd/knativeservings.operator.knative.dev --for=condition=Established
    kubectl wait --timeout=2m -n knative-operator deployment/knative-operator deployment/operator-webhook --for=condition=Available
    kubectl apply --server-side -f "{{ join(VENDOR_DIR, "tekton/operator.yaml") }}"
    kubectl -n tekton-operator create configmap tekton-config-defaults --from-literal=AUTOINSTALL_COMPONENTS=false --from-literal=DEFAULT_TARGET_NAMESPACE=tekton-pipelines --dry-run=client -o yaml | kubectl apply --server-side --force-conflicts -f -
    kubectl wait --timeout=2m crd/tektonconfigs.operator.tekton.dev --for=condition=Established
    kubectl wait --timeout=2m -n tekton-operator deployment/tekton-operator deployment/tekton-operator-webhook --for=condition=Available
    if ("{{ overlay }}" -eq "local") {
        foreach ($ns in @("knative-serving", "tekton-pipelines", "pipelines-as-code", "argocd")) {
            kubectl create namespace $ns --dry-run=client -o yaml | kubectl apply --server-side -f -
        }
        kubectl label namespace plateau knative-serving pipelines-as-code argocd plateau.dev/managed-by=plateau --overwrite
        kubectl apply -f "{{ join(K8S_DIR, "overlays/local/tls.yaml") }}"
        kubectl wait --timeout=2m -n plateau certificate/plateau-local-root-ca --for=condition=Ready
        kubectl wait --timeout=2m bundle/plateau-local-root-ca --for=condition=Synced
        kubectl -n tekton-pipelines create secret generic tekton-results-postgres --from-literal=POSTGRES_USER=postgres --from-literal=POSTGRES_PASSWORD=postgres --dry-run=client -o yaml | kubectl apply --server-side -f -
        kubectl -n tekton-pipelines create secret generic tekton-results-s3 --from-literal=S3_BUCKET_NAME=tekton-results --from-literal=S3_ENDPOINT=http://rustfs.plateau.svc.cluster.local:9000 --from-literal=S3_HOSTNAME_IMMUTABLE=true --from-literal=S3_REGION=us-east-1 --from-literal=S3_ACCESS_KEY_ID=rustfsplateau --from-literal=S3_SECRET_ACCESS_KEY=rustfsplateau --dry-run=client -o yaml | kubectl apply --server-side -f -
    }
    kubectl apply --server-side --force-conflicts -k "{{ join(K8S_DIR, "operators/overlays", overlay) }}"
    kubectl wait --timeout=5m -n knative-serving knativeserving/knative-serving --for=condition=Ready
    kubectl wait --timeout=5m tektonconfig/config --for=condition=Ready
    kubectl wait --timeout=3m -n pipelines-as-code deployment/pipelines-as-code-controller deployment/pipelines-as-code-watcher deployment/pipelines-as-code-webhook --for=condition=Available
    kubectl wait --timeout=3m -n argocd-operator-system deployment/argocd-operator-controller-manager --for=condition=Available

apply overlay="local":
    @{{ if overlay == "local" { "kubectl apply -f '" + join(K8S_DIR, "apps/namespace.yaml") + "'" } else { "" } }}
    @{{ if overlay == "local" { "kubectl -n plateau create configmap otel-cluster --from-literal=uid=\"$(kubectl get ns kube-system -o jsonpath='{.metadata.uid}')\" --dry-run=client -o yaml | kubectl apply -f -" } else { "" } }}
    @kubectl apply -k "{{ join(K8S_DIR, "overlays", overlay) }}"

delete overlay="local":
    @kubectl delete --ignore-not-found -k "{{ join(K8S_DIR, "overlays", overlay) }}"

[unix]
validate:
    @kubectl kustomize "{{ join(K8S_DIR, "operators/overlays/local") }}" >/dev/null
    @kubectl kustomize "{{ join(K8S_DIR, "operators/overlays/prod") }}" >/dev/null
    @kubectl kustomize "{{ join(K8S_DIR, "overlays/local") }}" >/dev/null
    @kubectl kustomize "{{ join(K8S_DIR, "overlays/prod") }}" >/dev/null

[windows]
validate:
    @kubectl kustomize "{{ join(K8S_DIR, "operators/overlays/local") }}" | Out-Null
    @if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    @kubectl kustomize "{{ join(K8S_DIR, "operators/overlays/prod") }}" | Out-Null
    @if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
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
