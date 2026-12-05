# 技术设计：K8s-Native 编排、Envoy Gateway 接入与 Admin 无状态化

## 1. 目录分层与职责（拒绝过度设计与机器名耦合）

```text
deploy/
├── docker/                       # 纯净生产级多阶段 Dockerfile（go-service.Dockerfile 拷单一 configs/）
└── k8s/
    ├── vendor/                   # 离线固化的上游控制器清单（cert-manager.yaml v1.21.3 / envoy-gateway.yaml v1.10.0）
    ├── infra/                    # 开发/单节点实验态中间件（PG/Redis/OpenFGA/Kafka/CH/Meili/RustFS/Mailpit/OO/OTel + Init Jobs）
    ├── apps/                     # namespace + kuberegistry RBAC + configmap + secret.example + openfga-setup + 5 Go + 3 Web
    ├── gateway/                  # GatewayClass + Gateway(:80/:443) + HTTPRoutes + SecurityPolicies
    └── overlays/                 # Kustomize 环境差异补丁层（仅区分通用环境形态，不含任何个人主机名）
        ├── local/                # 本地开发开箱即用（OrbStack / 本地 k3s）：包含 infra+apps+gateway、*.plateau.localhost、自签 CA Issuer
        └── prod/                 # 标准 K8s 集群（k3s --disable=traefik / 云 K8s）：不含 mailpit 与自签 CA，对接外部域名与 ClusterIssuer
```

### 1.1 `deploy/k8s/vendor/` 本地清单管理与 `just k8s::bootstrap`
将 `cert-manager`（**`v1.21.3`**）与 `Envoy Gateway`（**`v1.10.0`**）上游单文件清单提前下载并纳入 `deploy/k8s/vendor/`，避免每次集群初始化依赖 GitHub 外网下载，同时便于通过版本号升级审查：
- **`just k8s::vendor`**（升级控制器版本时执行）：按 `just/k8s.just` 顶部声明的 `CERT_MANAGER_VERSION`（`v1.21.3`）与 `ENVOY_GATEWAY_VERSION`（`v1.10.0`）拉取上游 YAML 覆写至 `deploy/k8s/vendor/{cert-manager,envoy-gateway}.yaml`。
- **`just k8s::bootstrap`**（新集群初始化时执行，纯本地文件零 GitHub 网络请求）：
  ```bash
  kubectl apply --server-side -f deploy/k8s/vendor/cert-manager.yaml
  kubectl wait --timeout=2m -n cert-manager deployment/cert-manager-webhook --for=condition=Available
  kubectl apply --server-side -f deploy/k8s/vendor/envoy-gateway.yaml
  kubectl wait --timeout=2m -n envoy-gateway-system deployment/envoy-gateway --for=condition=Available
  ```
- **仓库门禁适配**：在 `prek.toml` 的 `exclude` 中加入 `"deploy/k8s/vendor/**"`（豁免 `check-added-large-files` 500KB 拦截与行尾格式化改动上游产物），并在 `.gitattributes` 标记 `deploy/k8s/vendor/** linguist-vendored` 折叠 PR diff。

---

## 2. Tilt 开发工作流设计（TUI / Web UI 与 Go 原地热更新）

### 2.1 Tilt 配置文件与交互面板
- **仓库根 `Tiltfile`**：项目唯一开发编排入口，`just dev` 直接执行 `tilt up`。
- **可选本地覆盖 `tilt_config.json`**（加入 `.gitignore`）：开发者个人偏好配置（例如连远端开发集群时填入 `{"allowed_context": "..."}` 传给 `allow_k8s_contexts(...)`，无需污染仓库 `Tiltfile`）。
- **双面板状态监控（完全替代 `process-compose`）**：
  - **终端 TUI**：`tilt up` 启动后终端直接进入交互式面板（上下键选服务看实时日志、`r` 手动触发重跑、`Space` 一键打开网页）；
  - **Web UI（`http://localhost:10350`）**：通过 `labels=["infra"]`、`labels=["init"]`、`labels=["gateway"]`、`labels=["backend"]`、`labels=["web"]` 将全部中间件、初始化 Job、网关与 8 个前后端服务分组展示健康状态与耗时。

### 2.2 Go 服务热更新原理（非全量重建镜像，也非容器内跑 `air`）
严格遵循 [Tilt 官方 Go 最佳实践（`3-recommended`）](https://docs.tilt.dev/example_go.html)：
1. **宿主机增量交叉编译（`local_resource`）**：利用宿主机现成的 Go 编译缓存（`~/.cache/go-build`）执行：
   ```python
   local_resource(
       svc + '-compile',
       'CGO_ENABLED=0 GOOS=linux GOARCH=' + target_arch + ' go build -o .tiltbuild/' + svc + '/server ./app/' + svc + '/service/cmd/server',
       deps=['./app/' + svc + '/service', './api/gen/go', './security', './crud', './infra', './transport'],
       ignore=['./app/' + svc + '/service/**/*_test.go'],
       labels=['compile'],
   )
   ```
2. **容器内原地同步二进制并重启进程（`docker_build_with_restart` + `live_update`）**：
   ```python
   load('ext://restart_process', 'docker_build_with_restart')

   docker_build_with_restart(
       'plateau/' + svc + '-service',
       '.',
       dockerfile_contents='FROM alpine:3.21\nRUN apk add --no-cache ca-certificates tzdata\nWORKDIR /app\nCOPY .tiltbuild/' + svc + '/server /app/server\nCOPY app/' + svc + '/service/configs/ /app/configs/\n',
       entrypoint=['/app/server', '-conf', '/app/configs'],
       only=['.tiltbuild/' + svc, 'app/' + svc + '/service/configs'],
       live_update=[
           sync('.tiltbuild/' + svc + '/server', '/app/server'),
           sync('app/' + svc + '/service/configs', '/app/configs'),
       ],
   )
   ```
   - **首次启动**：构建一次极简 Alpine 运行时镜像；
   - **日常改代码/改配置**：不跑 `docker build`、不推镜像、不删建 Pod！宿主机 0.5~1s 增量编译完成后，Tilt 直接把新二进制流式拷入正在运行的容器并由 `restart_process` 重启进程，总耗时 ~1.5s，且 `deploy/docker/go-service.Dockerfile` 保持纯粹的生产多阶段构建不被开发逻辑污染。
3. **Web 前端低内存策略**：3 个前端在 `Tiltfile` 中直接采用生产 Dockerfile 构建运行（总内存 <250MB）；需要改某个前端页面时单独执行 `just web::<name>::dev`。

---

## 3. 服务发现与单一 `configs/` 收敛

- 下线 Consul 容器与所有 `registry.consul` 配置；5 个 Go 服务在 `app/<svc>/service/configs/bootstrap.yaml` 中统一开启：
  ```yaml
  registry:
    kubernetes:
      enable: true
  ```
- 在 `deploy/k8s/apps/rbac.yaml` 声明 `ServiceAccount: plateau-service` 及同 Namespace `Role` / `RoleBinding`（仅授予 `pods` 的 `get`, `list`, `watch`, `patch`, `update`）。
- 删除各服务 `configs/{local,docker}/`，拍平为单一 `app/<svc>/service/configs/`，环境变量默认值统一对齐集群内 DNS（`postgres:5432`、`redis:6379`、`http://openfga:8080`、`kafka:9092`、`http://identity-service:20000/keys`）与标准 `:443` 域名 `https://*.plateau.localhost`。

---

## 4. Envoy Gateway 完整配置细则（以 `identity` 作为统一认证源）

Envoy Gateway 无需手改网关静态配置文件，全部通过 `deploy/k8s/gateway/` 下的 Kubernetes 资源声明驱动：

### 4.1 `GatewayClass` 与 `Gateway`
- `GatewayClass`（`plateau-envoy`）：`controllerName: gateway.envoyproxy.io/gatewayclass-controller`（控制器自动在 `envoy-gateway-system` 拉起 Envoy Proxy 数据面与 `:80`/`:443` `LoadBalancer` Service；OrbStack 与 `k3s` ServiceLB 均原生绑定宿主机 `80`/`443`）。
- `Gateway`（`plateau-gateway`，位于 `plateau` Namespace）：
  - Listener `http` (`:80`)：挂载全局 HTTP -> HTTPS `301` 重定向 `HTTPRoute`；
  - Listener `https` (`:443`, `tls.mode: Terminate`)：引用 `cert-manager` 签发的泛域名证书 `Secret/plateau-wildcard-tls`。

### 4.2 `HTTPRoute` 路由拆分（关键：共享 Cookie 与 `/mcp` 隔离）
1. **`id-route`（`id.plateau.localhost`）**：`/v1/*`, `/authorize*`, `/oauth/*`, `/keys`, `/userinfo`, `/end_session`, `/.well-known/*`, `/docs*` -> `identity-service:20000`；其余 `/` -> `identity-web:20002`（无边缘拦截）。
2. **`admin-mcp-route`（`admin.plateau.localhost`）**：精确/前缀匹配 `/mcp` 与 `/.well-known/oauth-protected-resource*` -> `admin-service:20020`（**独立 `HTTPRoute`，不挂 OIDC 策略**，确保 AI Agent 携带 `aud=<origin>/mcp` Bearer Token 直连且 RFC 9728 元数据公开可读）。
3. **`admin-app-route`（`admin.plateau.localhost`）**：在**同一个 `HTTPRoute`** 内同时声明 `/v1/admin/*`、`/docs*` -> `admin-service:20020` 与 `/` -> `admin-web:20022`。
   - *设计原因*：Envoy Gateway OIDC 过滤器按绑定目标生成 Cookie 后缀并匹配 `redirectURL` / `logoutPath`；将 `admin` 前后端合并在同一 `HTTPRoute` 上挂载单一 `SecurityPolicy`，可保证页面访问、`/oauth2/callback` 回调、`/v1/admin/auth/logout` 登出与 `/v1/admin/*` API 请求共享同一套加密 OIDC Cookie！
4. **`rm-api-route` & `rm-docs-route`（`rm.plateau.localhost`）**：`/v1/*` 独立挂载 JWT 验签策略，`/docs*` 保持公开浏览。
5. **`blog-route`（`blog.plateau.localhost`）**：`/v1/*`, `/docs*` -> `blog-service:20990`；`/` -> `blog-web:20992`。

### 4.3 `SecurityPolicy` 精确清单（已对照 Envoy Gateway `v1.10.0` 源码校验）

#### (1) OIDC 客户端密钥 Secret（键名必须为 `"client-secret"`）
Envoy Gateway `v1.10.0`（`api/v1alpha1/oidc_types.go`）强制要求 `clientSecret` 指向包含 `"client-secret"` 键的 Opaque Secret（而 OIDC 会话 Cookie 的 AES-256-GCM HMAC 密钥由 Envoy Gateway 控制器自动在 `envoy-gateway-system` 生成，无需业务维护）：
```yaml
apiVersion: v1
kind: Secret
metadata:
  name: admin-oidc-client-secret
  namespace: plateau
type: Opaque
stringData:
  client-secret: "dev-admin-oidc-client-secret-32bytes" # overlays/prod 从外部机密注入
```

#### (2) `admin-oidc-policy`（浏览器登录卸载 + 自动续期 + 注入 Bearer Access Token）
```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: SecurityPolicy
metadata:
  name: admin-oidc-policy
  namespace: plateau
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: admin-app-route
  oidc:
    provider:
      issuer: "https://id.plateau.localhost"
      # 浏览器重定向走外部 HTTPS 域名
      authorizationEndpoint: "https://id.plateau.localhost/authorize"
      endSessionEndpoint: "https://id.plateau.localhost/end_session"
      # 网关后台 code 换 token 直连集群内 identity-service:20000（免容器内自签证书信任与回环）
      tokenEndpoint: "http://identity-service.plateau.svc.cluster.local:20000/oauth/token"
      backendRefs:
        - group: ""
          kind: Service
          name: identity-service
          port: 20000
    clientID: "admin"
    clientSecret:
      name: admin-oidc-client-secret
    scopes:
      - openid
      - profile
      - email
      - offline_access
    redirectURL: "https://admin.plateau.localhost/oauth2/callback"
    logoutPath: "/oauth2/logout"
    postLogoutRedirect:
      uri: "https://admin.plateau.localhost/"
    forwardAccessToken: true
    refreshToken: true
    # XHR/API 请求在会话彻底失效时直接返回 401，避免 fetch 被 302 跨域跳转触发浏览器 CORS 报错
    denyRedirect:
      headers:
        - name: "Sec-Fetch-Dest"
          type: Exact
          value: "empty"
```

同步在 `app/identity/service/configs/oidc.yaml` 对齐 `admin` 客户端注册项：
- `token_endpoint_auth_method`: 默认 `client_secret_basic`（与 Envoy Gateway `OAuth2Config_BASIC_AUTH` 精确匹配）；
- `redirect_uris`: `["${ADMIN_OIDC_REDIRECT_URI:https://admin.plateau.localhost/oauth2/callback}"]`；
- `post_logout_redirect_uris`: `["${ADMIN_PUBLIC_ORIGIN:https://admin.plateau.localhost}/"]`；
- `allowed_scopes`: `[openid, profile, email, offline_access]`；
- `allowed_grant_types`: `[authorization_code, refresh_token, client_credentials]`。

#### (3) `rm-jwt-policy`（边缘网关基于本地缓存 JWKS 验签）
```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: SecurityPolicy
metadata:
  name: rm-jwt-policy
  namespace: plateau
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: rm-api-route
  jwt:
    providers:
      - name: plateau-identity
        issuer: "https://id.plateau.localhost"
        audiences:
          - "https://rm.plateau.localhost"
        remoteJWKS:
          uri: "http://identity-service.plateau.svc.cluster.local:20000/keys"
          backendRefs:
            - group: ""
              kind: Service
              name: identity-service
              port: 20000
```

---

## 5. `admin` 纯无状态与零数据库化设计

- **契约正名**（`proto/plateau/admin/v1/access.proto`，移除旧 `auth.proto`）：定义 `AccessService.GetAccess`（`GET /v1/admin/access`），标记 `AUTHZ_MODE_NONE`（保持 `AUTHN_MODE_REQUIRED`），首次调用触发 `seed.Ensure(ctx)` 补齐超管，再查实时权限码，无 `access_admin` 时返回 `403`。
- **删除本地数据库与 SCS 会话**：删除 `app/admin/service/internal/data/ent/**`、`schema/`、`generate.go`、`session.yaml` 及 `create-databases.sh` 中的 `admin` 库。
- **双 `jwt.Authenticator` 受众隔离**：
  - `internal/server/http.go` 直接复用 `oidcCfg.GetClientId()` 校验 `aud = "admin"`（匹配 Envoy Gateway 标准 OIDC 换取的 `HumanClaims` Access Token，无需额外冗余配置项）；
  - `internal/server/mcp.go` 校验 `aud = "${ADMIN_MCP_RESOURCE_URI}"`（匹配 AI Agent RFC 8707 Token）。
- **`app/admin/web` 交互**：改为调用 `access.GetAccess({})`，退出登录执行 `window.location.assign('/oauth2/logout')`；API 收到 `401`（由 Envoy `denyRedirect` 返回）时触发页面跳转重新进入网关 OIDC 登录，`GetAccess` 返回 `403` 时展示无权限页。

---

## 6. CI 脱离 Compose 设计

- `.github/workflows/ci.yml`：
  - 移除 `docker compose`；`integration` 任务改用 GitHub Actions `services:`（`postgres:18-alpine`、`redis:8.12.0-alpine`）加 `openfga/openfga:v1.23.0` 容器运行 `setup-integration-env.sh`；
  - 新增 `just k8s::validate` 步骤，对 `deploy/k8s/overlays/local` 与 `deploy/k8s/overlays/prod` 执行 `kubectl kustomize` 校验。
