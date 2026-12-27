import "just/settings.just"

mod service 'just/services.just'
mod web 'just/webs.just'

ROOT_DIR := justfile_directory()
JUST := just_executable()
BUF_GO_GEN_TEMPLATE := env("BUF_GO_GEN_TEMPLATE", "buf.go.gen.yaml")
BUF_TS_GEN_TEMPLATE := env("BUF_TS_GEN_TEMPLATE", "buf.typescript.gen.yaml")
BUF_BREAKING_AGAINST := env("BUF_BREAKING_AGAINST", ".git#ref=origin/main")
API_TS_PACKAGE := env("API_TS_PACKAGE", "@plateau/api")
PNPM := env("PNPM", "pnpm")
ENV_FILE := env("ENV_FILE", join(ROOT_DIR, ".env"))
OPENFGA_API_URL := env("FGA_API_URL", "")
OPENFGA_MODEL := env("OPENFGA_MODEL", "manifests/openfga/fga.mod")
OPENFGA_TESTS := env("OPENFGA_TESTS", "manifests/openfga/*.fga.yaml")
OPENFGA_TUPLES := env("OPENFGA_TUPLES", "manifests/openfga/tuples/platform-services.yaml")
OPENFGA_SCRIPT_UNIX := env("OPENFGA_SCRIPT_UNIX", join(ROOT_DIR, "manifests/scripts/openfga/openfga.sh"))
OPENFGA_SCRIPT_WINDOWS := env("OPENFGA_SCRIPT_WINDOWS", join(ROOT_DIR, "manifests/scripts/openfga/openfga.ps1"))
VERSION_ENV := env("VERSION", "")
VERSION := if VERSION_ENV != "" { VERSION_ENV } else { `git describe --tags --always --dirty` }
GOVERSION := `go version`

help:
    @just --list --list-submodules

env:
    @echo "ROOT_DIR: {{ ROOT_DIR }}"
    @echo "VERSION: {{ VERSION }}"
    @echo "GOVERSION: {{ GOVERSION }}"
    @echo "ENV_FILE: {{ ENV_FILE }}"

[unix]
init:
    @mise install
    @prek install
    @"{{ PNPM }}" install --frozen-lockfile
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" web::install

[windows]
init:
    @mise install
    @prek install
    @& "{{ PNPM }}" install --frozen-lockfile
    @& "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" web::install

api: api-go api-ts

[working-directory(ROOT_DIR)]
api-go:
    @buf generate proto --template "{{ BUF_GO_GEN_TEMPLATE }}"

[unix]
[working-directory(ROOT_DIR)]
api-ts:
    @buf generate proto --template "{{ BUF_TS_GEN_TEMPLATE }}"

[windows]
[working-directory(ROOT_DIR)]
api-ts:
    @buf generate proto --template "{{ BUF_TS_GEN_TEMPLATE }}"

[unix]
[working-directory(ROOT_DIR)]
api-ts-check:
    @"{{ PNPM }}" --filter {{ API_TS_PACKAGE }} typecheck

[windows]
[working-directory(ROOT_DIR)]
api-ts-check:
    @& "{{ PNPM }}" --filter {{ API_TS_PACKAGE }} typecheck

conf: service::gen-conf
ent: service::gen-ent
openapi: service::openapi
wire: service::wire

gen: api service::_gen

[unix]
[working-directory(ROOT_DIR)]
_gen-go-pb:
    @buf generate proto --template '{"version":"v2","plugins":[{"local":["go","tool","protoc-gen-go"],"out":"api/gen/go","opt":"paths=source_relative"}]}'

[windows]
[working-directory(ROOT_DIR)]
_gen-go-pb:
    @buf generate proto --template '{\"version\":\"v2\",\"plugins\":[{\"local\":[\"go\",\"tool\",\"protoc-gen-go\"],\"out\":\"api/gen/go\",\"opt\":\"paths=source_relative\"}]}'

gen-fresh: gen-clean _gen-go-pb gen

[unix]
[working-directory(ROOT_DIR)]
gen-check:
    #!/usr/bin/env bash
    set -euo pipefail
    GOWORK=off "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" gen
    paths=(
        'api/gen/go'
        'api/gen/ts'
        'web/packages/plateau-utils/src/gen'
        ':(glob)**/wire_gen.go'
        ':(glob)app/*/service/internal/conf/gen'
        ':(glob)app/*/service/internal/data/ent'
        ':(glob)app/*/service/**/openapi.yaml'
    )
    status=0
    if ! git diff --exit-code --stat -- "${paths[@]}"; then
        echo "Generated files are out of date (tracked diffs above)." >&2
        status=1
    fi
    untracked=$(git ls-files --others --exclude-standard -- "${paths[@]}")
    if [ -n "$untracked" ]; then
        echo "Untracked generated files detected:" >&2
        printf '%s\n' "$untracked" >&2
        status=1
    fi
    exit "$status"

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
[working-directory(ROOT_DIR)]
gen-check:
    $ErrorActionPreference = "Stop"
    $env:GOWORK = "off"
    & "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" gen
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    $paths = @(
        "api/gen/go",
        "api/gen/ts",
        "web/packages/plateau-utils/src/gen",
        ":(glob)**/wire_gen.go",
        ":(glob)app/*/service/internal/conf/gen",
        ":(glob)app/*/service/internal/data/ent",
        ":(glob)app/*/service/**/openapi.yaml"
    )
    $failed = $false
    git diff --exit-code --stat -- @paths
    if ($LASTEXITCODE -ne 0) {
        Write-Error "Generated files are out of date (tracked diffs above)."
        $failed = $true
    }
    $untracked = git ls-files --others --exclude-standard -- @paths
    if ($untracked) {
        Write-Error ("Untracked generated files detected:`n" + ($untracked -join "`n"))
        $failed = $true
    }
    if ($failed) { exit 1 }

[unix]
_gen-clean-files:
    rm -rf -- "{{ join(ROOT_DIR, "api/gen/go") }}" "{{ join(ROOT_DIR, "api/gen/ts") }}" "{{ join(ROOT_DIR, "web/packages/plateau-utils/src/gen") }}"

[windows]
_gen-clean-files:
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue @("{{ join(ROOT_DIR, "api/gen/go") }}", "{{ join(ROOT_DIR, "api/gen/ts") }}", "{{ join(ROOT_DIR, "web/packages/plateau-utils/src/gen") }}")

gen-clean: _gen-clean-files

build: gen service::_build web::build

lint: api-ts-check lint-proto lint-go

[working-directory(ROOT_DIR)]
test *args:
    @go test -race -count=1 {{ args }} ./...

[working-directory(ROOT_DIR)]
lint-go *args:
    @golangci-lint run {{ args }} ./...

[working-directory(ROOT_DIR)]
lint-proto *args:
    @buf lint {{ args }}

[working-directory(ROOT_DIR)]
fmt-proto-check *args:
    @buf format -d --exit-code {{ args }}

[working-directory(ROOT_DIR)]
breaking *args:
    @buf breaking proto --exclude-imports --against "{{ BUF_BREAKING_AGAINST }}" {{ args }}

clean: service::clean

[working-directory(ROOT_DIR)]
dev:
    @dekit up
    @dekit wait +autostart --timeout 5m

[working-directory(ROOT_DIR)]
dev-ui:
    @dekit attach

[working-directory(ROOT_DIR)]
dev-down:
    @dekit down
    @docker compose --env-file "{{ ENV_FILE }}" down

[working-directory(ROOT_DIR)]
dev-infra:
    @docker compose --env-file "{{ ENV_FILE }}" up --detach --wait --wait-timeout 120
    @just openfga-setup
    @just service::identity::keygen

openfga-model-validate:
    @fga model validate --file "{{ OPENFGA_MODEL }}"

openfga-model-test: openfga-model-validate
    @fga model test --tests "{{ OPENFGA_TESTS }}"

[unix]
openfga-init: openfga-model-test
    @bash "{{ OPENFGA_SCRIPT_UNIX }}" init --model "{{ OPENFGA_MODEL }}" --env-file "{{ ENV_FILE }}" --api-url "{{ OPENFGA_API_URL }}"

[windows]
openfga-init: openfga-model-test
    @powershell -NoProfile -ExecutionPolicy Bypass -File "{{ OPENFGA_SCRIPT_WINDOWS }}" init -Model "{{ OPENFGA_MODEL }}" -EnvFile "{{ ENV_FILE }}" -ApiUrl "{{ OPENFGA_API_URL }}"

[unix]
openfga-model-apply: openfga-model-test
    @bash "{{ OPENFGA_SCRIPT_UNIX }}" apply --model "{{ OPENFGA_MODEL }}" --env-file "{{ ENV_FILE }}" --api-url "{{ OPENFGA_API_URL }}"

[windows]
openfga-model-apply: openfga-model-test
    @powershell -NoProfile -ExecutionPolicy Bypass -File "{{ OPENFGA_SCRIPT_WINDOWS }}" apply -Model "{{ OPENFGA_MODEL }}" -EnvFile "{{ ENV_FILE }}" -ApiUrl "{{ OPENFGA_API_URL }}"

[unix]
openfga-tuple-sync:
    @bash "{{ OPENFGA_SCRIPT_UNIX }}" sync-tuples --tuples-file "{{ OPENFGA_TUPLES }}" --env-file "{{ ENV_FILE }}" --api-url "{{ OPENFGA_API_URL }}"

[windows]
openfga-tuple-sync:
    @powershell -NoProfile -ExecutionPolicy Bypass -File "{{ OPENFGA_SCRIPT_WINDOWS }}" sync-tuples -TuplesFile "{{ OPENFGA_TUPLES }}" -EnvFile "{{ ENV_FILE }}" -ApiUrl "{{ OPENFGA_API_URL }}"

[unix]
openfga-setup: openfga-init
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" --dotenv-path "{{ ENV_FILE }}" openfga-tuple-sync

[windows]
openfga-setup: openfga-init
    @& "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" --dotenv-path "{{ ENV_FILE }}" openfga-tuple-sync
