import "settings.just"

ROOT_DIR := clean(join(module_directory(), ".."))
CONTROLLER_DIR := env("PLATEAU_CONTROLLER_DIR", join(ROOT_DIR, "controller"))
SCAFFOLD_DIR := join(cache_directory(), "plateau-" + uuid(), "controller")
GOWORK := "off"
GOMAXPROCS := "4"
GOMEMLIMIT := "4GiB"

# 显示脚手架与清单生成工具版本
version:
    @kubebuilder version
    @controller-gen --version

[unix]
_prepare:
    @mkdir -p {{ quote(SCAFFOLD_DIR) }}

[windows]
_prepare:
    @New-Item -ItemType Directory -Path {{ quote(SCAFFOLD_DIR) }} | Out-Null

# 在独立缓存目录生成供选取的 API、调谐器和 Manager
[working-directory(SCAFFOLD_DIR)]
scaffold group="devops" kind="Application" version="v1alpha1": _prepare
    @kubebuilder init --domain plateau.dev --repo github.com/HoronLee/plateau/controller --project-name plateau-controller --multigroup --fetch-deps=false
    @kubebuilder create api --group {{ quote(group) }} --version {{ quote(version) }} --kind {{ quote(kind) }} --resource=true --controller=true --namespaced=true --make=false
    @echo {{ quote(SCAFFOLD_DIR) }}

# 在 API 类型旁生成 DeepCopy 方法
[working-directory(CONTROLLER_DIR)]
generate:
    @controller-gen object paths=./api/...

# 在同级 deploy/k8s/controller 下生成 CRD 和 RBAC
[working-directory(CONTROLLER_DIR)]
manifests:
    @controller-gen crd rbac:roleName=plateau-controller-manager paths=./... output:crd:artifacts:config=../deploy/k8s/controller/crd/bases output:rbac:artifacts:config=../deploy/k8s/controller/rbac
