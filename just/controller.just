import "settings.just"

ROOT_DIR := clean(join(module_directory(), ".."))
CONTROLLER_DIR := env("PLATEAU_CONTROLLER_DIR", join(ROOT_DIR, "controller"))
ENVTEST_K8S_VERSION := env("ENVTEST_K8S_VERSION", "1.37.x")
JUST := just_executable()
GOWORK := "off"
GOMAXPROCS := "4"
GOMEMLIMIT := "4GiB"

# 显示脚手架、清单生成与 envtest 工具版本
version:
    @kubebuilder version
    @controller-gen --version
    @setup-envtest version

[unix]
_prepare-controller-dir:
    @mkdir -p {{ quote(CONTROLLER_DIR) }}

[windows]
_prepare-controller-dir:
    @New-Item -ItemType Directory -Force -Path {{ quote(CONTROLLER_DIR) }} | Out-Null

# 使用 Kubebuilder 初始化 controller/ 骨架，并清理独立单仓冗余文件以复用仓库根 go.mod
[unix]
[working-directory(CONTROLLER_DIR)]
init: _prepare-controller-dir
    #!/usr/bin/env bash
    set -euo pipefail
    kubebuilder init --domain plateau.dev --repo github.com/HoronLee/plateau/controller --project-name plateau-controller --multigroup --fetch-deps=false
    rm -rf go.mod go.sum Makefile Dockerfile config test .github .devcontainer .gitignore .dockerignore .golangci.yml .custom-gcl.yml README.md AGENTS.md

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
[working-directory(CONTROLLER_DIR)]
init: _prepare-controller-dir
    $ErrorActionPreference = "Stop"
    kubebuilder init --domain plateau.dev --repo github.com/HoronLee/plateau/controller --project-name plateau-controller --multigroup --fetch-deps=false
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    $junk = @("go.mod", "go.sum", "Makefile", "Dockerfile", "config", "test", ".github", ".devcontainer", ".gitignore", ".dockerignore", ".golangci.yml", ".custom-gcl.yml", "README.md", "AGENTS.md")
    foreach ($item in $junk) {
        Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $item
    }

[unix]
[working-directory(CONTROLLER_DIR)]
_pre-scaffold:
    @mkdir -p config/default config/rbac
    @printf 'resources:\n#- ../crd\n#- ../webhook\n' > config/default/kustomization.yaml
    @printf 'resources:\n- role.yaml\n\n' > config/rbac/kustomization.yaml

[windows]
[working-directory(CONTROLLER_DIR)]
_pre-scaffold:
    @New-Item -ItemType Directory -Force -Path "config/default", "config/rbac" | Out-Null
    @Set-Content -Encoding utf8 -Path "config/default/kustomization.yaml" -Value "resources:`n#- ../crd`n#- ../webhook"
    @Set-Content -Encoding utf8 -Path "config/rbac/kustomization.yaml" -Value "resources:`n- role.yaml`n"

[unix]
[working-directory(CONTROLLER_DIR)]
_post-scaffold:
    #!/usr/bin/env bash
    set -euo pipefail
    rm -rf config
    python3 - <<'PY'
    import glob

    old_crd = 'filepath.Join("..", "..", "..", "config", "crd", "bases")'
    new_crd = 'filepath.Join("..", "..", "..", "..", "deploy", "k8s", "controller", "crd", "bases")'
    old_entry = "func TestControllers(t *testing.T) {\n\tRegisterFailHandler(Fail)"
    new_entry = (
        "func TestControllers(t *testing.T) {\n"
        '\tif os.Getenv("KUBEBUILDER_ASSETS") == "" && getFirstFoundEnvTestBinaryDir() == "" {\n'
        '\t\tt.Skip("KUBEBUILDER_ASSETS not set; run \'just controller::test\' to execute envtest suite")\n'
        "\t}\n"
        "\tRegisterFailHandler(Fail)"
    )

    for path in glob.glob("internal/controller/**/suite_test.go", recursive=True):
        with open(path, encoding="utf-8") as f:
            src = f.read()
        updated = src.replace(old_crd, new_crd)
        if 'os.Getenv("KUBEBUILDER_ASSETS")' not in updated:
            updated = updated.replace(old_entry, new_entry, 1)
        if updated != src:
            with open(path, "w", encoding="utf-8") as f:
                f.write(updated)
    PY

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
[working-directory(CONTROLLER_DIR)]
_post-scaffold:
    $ErrorActionPreference = "Stop"
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue config
    $oldCrd = 'filepath.Join("..", "..", "..", "config", "crd", "bases")'
    $newCrd = 'filepath.Join("..", "..", "..", "..", "deploy", "k8s", "controller", "crd", "bases")'
    $oldEntry = "func TestControllers(t *testing.T) {`n`tRegisterFailHandler(Fail)"
    $newEntry = "func TestControllers(t *testing.T) {`n`tif os.Getenv(`"KUBEBUILDER_ASSETS`") == `"`" && getFirstFoundEnvTestBinaryDir() == `"`" {`n`t`tt.Skip(`"KUBEBUILDER_ASSETS not set; run 'just controller::test' to execute envtest suite`")`n`t}`n`tRegisterFailHandler(Fail)"
    Get-ChildItem -Path "internal/controller" -Filter "suite_test.go" -Recurse -ErrorAction SilentlyContinue | ForEach-Object {
        $src = [System.IO.File]::ReadAllText($_.FullName)
        $updated = $src.Replace($oldCrd, $newCrd)
        if (-not $updated.Contains('os.Getenv("KUBEBUILDER_ASSETS")')) {
            $updated = $updated.Replace($oldEntry, $newEntry)
        }
        if ($updated -ne $src) {
            [System.IO.File]::WriteAllText($_.FullName, $updated)
        }
    }

# 在 controller/ 原地创建 API 类型或 Reconciler，清理多余 config 并同步外部 deploy/k8s/controller 清单
[working-directory(CONTROLLER_DIR)]
create-api group kind version="v1alpha1" *args="--resource=true --controller=true --namespaced=true":
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::_pre-scaffold
    @kubebuilder create api --group {{ quote(group) }} --version {{ quote(version) }} --kind {{ quote(kind) }} --make=false {{ args }}
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::_post-scaffold
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::generate
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::manifests

# 在 controller/ 原地创建 Webhook，清理多余 config 并同步外部 deploy/k8s/controller 清单
[working-directory(CONTROLLER_DIR)]
create-webhook group kind version="v1alpha1" *args="--defaulting --programmatic-validation":
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::_pre-scaffold
    @kubebuilder create webhook --group {{ quote(group) }} --version {{ quote(version) }} --kind {{ quote(kind) }} --make=false {{ args }}
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::_post-scaffold
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::generate
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" controller::manifests

# 在 API 类型旁生成 DeepCopy 方法
[working-directory(CONTROLLER_DIR)]
generate:
    @controller-gen object:headerFile="hack/boilerplate.go.txt" paths="./api/..."

# 直接向外部 deploy/k8s/controller 生成 CRD、RBAC（及存在标记时的 Webhook 清单）
[working-directory(CONTROLLER_DIR)]
manifests:
    @controller-gen crd rbac:roleName=plateau-controller-manager webhook paths="./..." output:crd:artifacts:config=../deploy/k8s/controller/crd/bases output:rbac:artifacts:config=../deploy/k8s/controller/rbac output:webhook:artifacts:config=../deploy/k8s/controller/webhook

# 自动通过 setup-envtest 注入 KUBEBUILDER_ASSETS 并运行控制器单测与 envtest 集成测试
[unix]
[working-directory(ROOT_DIR)]
test *args:
    #!/usr/bin/env bash
    set -euo pipefail
    export KUBEBUILDER_ASSETS="$(setup-envtest use "{{ ENVTEST_K8S_VERSION }}" -p path)"
    go test -race -count=1 {{ args }} ./controller/...

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
[working-directory(ROOT_DIR)]
test *args:
    $ErrorActionPreference = "Stop"
    $env:KUBEBUILDER_ASSETS = (setup-envtest use "{{ ENVTEST_K8S_VERSION }}" -p path).Trim()
    go test -race -count=1 {{ args }} ./controller/...
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
