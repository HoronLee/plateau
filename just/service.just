import "settings.just"

COMPONENT_DIR := module_directory()
ROOT_DIR := clean(join(COMPONENT_DIR, "../../.."))
SERVICE_NAME := env("SERVICE_NAME", file_name(parent_directory(COMPONENT_DIR)))
SERVICE_MODULE := "app/" + file_name(parent_directory(COMPONENT_DIR)) + "/service"

VERSION_ENV := env("VERSION", "")
VERSION := if VERSION_ENV != "" { VERSION_ENV } else { `git describe --tags --always --dirty` }
GOVERSION := `go version`
CONF := env("CONF", "./configs/local/")
BUILD_CGO_ENABLED := env("CGO_ENABLED", "0")
GOFLAGS := env("GOFLAGS", "")
LDFLAGS := env("LDFLAGS", "-X main.Version=" + VERSION + " -X main.Name=" + SERVICE_NAME + ".service")
JUST := just_executable()
ENT_GENERATOR := join(COMPONENT_DIR, "internal/data/generate.go")
CONF_PROTO_DIR := join(COMPONENT_DIR, "internal/conf")
OPENAPI_PROTO_PATHS := ""
CMD_DIR := join(COMPONENT_DIR, "cmd")
SERVER_DIR := join(CMD_DIR, "server")

[unix]
help:
    @"{{ JUST }}" --justfile "{{ join(COMPONENT_DIR, "justfile") }}" --list

[windows]
help:
    @& "{{ JUST }}" --justfile "{{ join(COMPONENT_DIR, "justfile") }}" --list

env:
    @echo "COMPONENT_DIR: {{ COMPONENT_DIR }}"
    @echo "ROOT_DIR: {{ ROOT_DIR }}"
    @echo "SERVICE_MODULE: {{ SERVICE_MODULE }}"
    @echo "SERVICE_NAME: {{ SERVICE_NAME }}"
    @echo "VERSION: {{ VERSION }}"
    @echo "GOVERSION: {{ GOVERSION }}"
    @echo "CONF: {{ CONF }}"

[unix]
_root-api-go:
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api-go

[windows]
_root-api-go:
    @& "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api-go

api: _root-api-go

[unix]
[working-directory(ROOT_DIR)]
gen-conf:
    @if [ -d "{{ CONF_PROTO_DIR }}" ] && find "{{ CONF_PROTO_DIR }}" -maxdepth 1 -name '*.proto' | grep -q .; then buf generate "{{ SERVICE_MODULE }}/internal/conf" --template buf.conf.gen.yaml -o "{{ SERVICE_MODULE }}/internal/conf"; else echo "No internal/conf protos found for {{ SERVICE_NAME }}, skipping gen-conf"; fi

[windows]
[working-directory(ROOT_DIR)]
gen-conf:
    @if ((Test-Path -LiteralPath "{{ CONF_PROTO_DIR }}" -PathType Container) -and (Get-ChildItem -LiteralPath "{{ CONF_PROTO_DIR }}" -Filter *.proto -File)) { buf generate "{{ SERVICE_MODULE }}/internal/conf" --template buf.conf.gen.yaml -o "{{ SERVICE_MODULE }}/internal/conf" } else { Write-Output "No internal/conf protos found for {{ SERVICE_NAME }}, skipping gen-conf" }

[unix]
[working-directory(ROOT_DIR)]
openapi:
    @if [ -n "{{ OPENAPI_PROTO_PATHS }}" ]; then set --; for p in {{ OPENAPI_PROTO_PATHS }}; do set -- "$@" --path "$p"; done; buf generate --template buf.openapi.gen.yaml "$@" -o "{{ SERVICE_MODULE }}"; else echo "No OPENAPI_PROTO_PATHS declared for {{ SERVICE_NAME }}, skipping openapi"; fi

[windows]
[working-directory(ROOT_DIR)]
openapi:
    @if (-not [string]::IsNullOrWhiteSpace("{{ OPENAPI_PROTO_PATHS }}")) { $args = @(); foreach ($p in ("{{ OPENAPI_PROTO_PATHS }}" -split '\s+')) { if ($p) { $args += @("--path", $p) } }; buf generate --template buf.openapi.gen.yaml @args -o "{{ SERVICE_MODULE }}" } else { Write-Output "No OPENAPI_PROTO_PATHS declared for {{ SERVICE_NAME }}, skipping openapi" }

[working-directory(COMPONENT_DIR)]
wire:
    @{{ if path_exists(SERVER_DIR) { "go tool wire ./cmd/server" } else { "echo No cmd/server directory found for " + SERVICE_NAME + ", skipping wire" } }}

[working-directory(COMPONENT_DIR)]
gen-ent:
    @{{ if path_exists(ENT_GENERATOR) { "go generate ./internal/data" } else { "echo No Ent generator found for " + SERVICE_NAME + ", skipping" } }}

_gen: gen-conf openapi wire gen-ent

gen: api _gen

[unix]
[working-directory(COMPONENT_DIR)]
_build:
    @if [ -d "{{ CMD_DIR }}" ]; then mkdir -p ./bin && CGO_ENABLED="{{ BUILD_CGO_ENABLED }}" go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./bin/ ./...; else echo "No cmd directory found for {{ SERVICE_NAME }}, skipping build"; fi

[windows]
[working-directory(COMPONENT_DIR)]
_build:
    @if (Test-Path -LiteralPath "{{ CMD_DIR }}" -PathType Container) { New-Item -ItemType Directory -Force -Path ./bin | Out-Null; $env:CGO_ENABLED = "{{ BUILD_CGO_ENABLED }}"; go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./bin/ ./... } else { Write-Output "No cmd directory found for {{ SERVICE_NAME }}, skipping build" }

build: gen _build

[unix]
[working-directory(COMPONENT_DIR)]
run:
    @mkdir -p ./tmp && go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./tmp/server ./cmd/server && { CA_BUNDLE="{{ join(ROOT_DIR, "manifests/traefik/certs/ca-bundle.crt") }}"; if [ -z "${SSL_CERT_FILE:-}" ] && [ -s "$CA_BUNDLE" ]; then export SSL_CERT_FILE="$CA_BUNDLE"; fi; exec ./tmp/server -conf "{{ CONF }}"; }

[windows]
[working-directory(COMPONENT_DIR)]
run:
    @New-Item -ItemType Directory -Force -Path ./tmp | Out-Null; go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./tmp/server.exe ./cmd/server; if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }; & ./tmp/server.exe -conf "{{ CONF }}"

[unix]
[working-directory(COMPONENT_DIR)]
dev:
    @CA_BUNDLE="{{ join(ROOT_DIR, "manifests/traefik/certs/ca-bundle.crt") }}"; if [ -z "${SSL_CERT_FILE:-}" ] && [ -s "$CA_BUNDLE" ]; then export SSL_CERT_FILE="$CA_BUNDLE"; fi; exec air

[windows]
[working-directory(COMPONENT_DIR)]
dev:
    @air

app: build

[unix]
[working-directory(COMPONENT_DIR)]
_clean-files:
    go clean
    rm -f coverage.out openapi.yaml internal/assets/openapi.yaml
    rm -rf bin tmp

[windows]
[working-directory(COMPONENT_DIR)]
_clean-files:
    go clean
    Remove-Item -Force -ErrorAction SilentlyContinue @("coverage.out", "openapi.yaml", "internal/assets/openapi.yaml")
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue @("bin", "tmp")

clean: _clean-files

[unix]
[working-directory(COMPONENT_DIR)]
lint-go:
    @golangci-lint run ./...

[windows]
[working-directory(COMPONENT_DIR)]
lint-go:
    golangci-lint run ./...
