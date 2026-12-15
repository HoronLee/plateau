load('ext://restart_process', 'docker_build_with_restart')

allow_k8s_contexts([
    'default',
    'k3s',
    'minikube',
    'kind-kind',
    'orbstack',
    'docker-desktop',
    'rancher-desktop',
    'colima',
])

config.define_string_list('to-run', args=True)
config.define_bool('blog', False, '启用已暂停维护的 blog 示例应用及 meilisearch')
config.define_bool('purge-data', False, '在 tilt down 时一并删除持久化 PVC 数据卷（仍保留本地根 CA）')
tilt_args = config.parse()

cfg = read_json('tilt_config.json', default={})
if cfg.get('allowed_context'):
    allow_k8s_contexts(cfg['allowed_context'])

overlay = cfg.get('overlay', 'local')
to_run = tilt_args.get('to-run', [])
enable_blog = tilt_args.get('blog', False) or bool(cfg.get('enable_blog', False))
purge_data = tilt_args.get('purge-data', False)
for name in to_run:
    if name in ('blog-compile', 'blog-service', 'blog-web', 'meilisearch'):
        enable_blog = True
if to_run:
    config.set_enabled_resources(to_run)

detected_arch = str(local(
    "kubectl get nodes -o jsonpath='{.items[0].status.nodeInfo.architecture}' 2>/dev/null || uname -m",
    quiet=True,
)).strip()
default_arch = 'arm64' if detected_arch in ('arm64', 'aarch64') else 'amd64'
target_arch = cfg.get('goarch', default_arch)

BLOG_DISABLED_K8S_NAMES = [
    'blog-service',
    'blog-web',
    'blog-route',
    'meilisearch',
    'meilisearch-data',
]

KEEP_LOCAL_TLS_OBJECTS = [
    ('Issuer', 'plateau-selfsigned-issuer'),
    ('Certificate', 'plateau-local-root-ca'),
    ('Issuer', 'plateau-local-ca-issuer'),
    ('Certificate', 'plateau-wildcard-tls'),
    ('Certificate', 'plateau-run-wildcard-tls'),
]

rendered_objects = []
if overlay == 'local':
    cluster_uid = str(local("kubectl get namespace kube-system -o jsonpath='{.metadata.uid}'", quiet=True)).strip()
    if not cluster_uid:
        fail('无法取得工作负载集群的 kube-system UID')
    rendered_objects.append({
        'apiVersion': 'v1',
        'kind': 'ConfigMap',
        'metadata': {'name': 'otel-cluster', 'namespace': 'plateau'},
        'data': {'uid': cluster_uid},
    })
    runtime = str(local("kubectl get nodes -o jsonpath='{.items[0].status.nodeInfo.containerRuntimeVersion}'", quiet=True))
for obj in decode_yaml_stream(kustomize('deploy/k8s/overlays/' + overlay)):
    if not obj:
        continue
    kind = obj.get('kind')
    meta = obj.get('metadata', {})
    name = meta.get('name')
    ns = meta.get('namespace')
    if not enable_blog and name in BLOG_DISABLED_K8S_NAMES:
        continue
    if overlay == 'local' and kind == 'DaemonSet' and name == 'otel-application-logs' and runtime.startswith('docker://'):
        # OrbStack 的 Pod 日志文件以软链接指向节点运行时的 JSON 日志。
        pod = obj['spec']['template']['spec']
        path = '/var/lib/docker/containers'
        pod['volumes'].append({'name': 'runtime-logs', 'hostPath': {'path': path, 'type': 'Directory'}})
        pod['containers'][0]['volumeMounts'].append({'name': 'runtime-logs', 'mountPath': path, 'readOnly': True})
    keep_pvc = kind == 'PersistentVolumeClaim' and not purge_data
    keep_tls = overlay == 'local' and (kind, name) in KEEP_LOCAL_TLS_OBJECTS
    keep_knative_cm = ns == 'knative-serving' and kind == 'ConfigMap'
    if keep_pvc or keep_tls or keep_knative_cm:
        obj['metadata'].setdefault('annotations', {})['tilt.dev/down-policy'] = 'keep'
    rendered_objects.append(obj)
k8s_yaml(encode_yaml_stream(rendered_objects))

# ------------------------------------------------------------------------------
# Go 微服务：宿主机增量交叉编译 + 容器内原地同步二进制并秒级重启进程
# ------------------------------------------------------------------------------
GO_SERVICES = ['identity', 'audit', 'admin', 'resourcemanager', 'cloudrun']
if enable_blog:
    GO_SERVICES.append('blog')

for svc in GO_SERVICES:
    local_resource(
        svc + '-compile',
        'CGO_ENABLED=0 GOOS=linux GOARCH=' + target_arch + ' go build -o .tiltbuild/' + svc + '/server ./app/' + svc + '/service/cmd/server',
        deps=[
            './app/' + svc + '/service',
            './api/gen/go',
            './security',
            './crud',
            './infra',
            './transport',
        ],
        ignore=[
            './app/' + svc + '/service/**/*_test.go',
            './app/' + svc + '/service/configs/secrets',
            './app/' + svc + '/service/bin',
            './app/' + svc + '/service/tmp',
        ],
        labels=['compile'],
    )

    docker_build_with_restart(
        'plateau/' + svc + '-service',
        '.',
        dockerfile_contents='\n'.join([
            'FROM --platform=linux/' + target_arch + ' alpine:3.24',
            'RUN apk add --no-cache ca-certificates tzdata && mkdir -p /app && chown -R 10001:10001 /app',
            'WORKDIR /app',
            'COPY --chown=10001:10001 .tiltbuild/' + svc + '/server /app/server',
            'COPY --chown=10001:10001 app/' + svc + '/service/configs/ /app/configs/',
            '',
        ]),
        entrypoint=['/app/server', '-conf', '/app/configs'],
        restart_file='/app/.restart-proc',
        only=['.tiltbuild/' + svc, 'app/' + svc + '/service/configs'],
        ignore=['app/' + svc + '/service/configs/secrets'],
        live_update=[
            sync('.tiltbuild/' + svc + '/server', '/app/server'),
            sync('app/' + svc + '/service/configs', '/app/configs'),
        ],
    )

# ------------------------------------------------------------------------------
# OpenFGA 初始化镜像与前端生产镜像
# ------------------------------------------------------------------------------
docker_build(
    'plateau/openfga-setup',
    '.',
    dockerfile='deploy/docker/openfga-setup.Dockerfile',
    only=[
        'manifests/openfga',
        'manifests/scripts/openfga/openfga.sh',
        'deploy/docker/openfga-setup-entrypoint.sh',
    ],
)

docker_build(
    'plateau/identity-web',
    '.',
    dockerfile='deploy/docker/nextjs-web.Dockerfile',
    build_args={
        'APP': 'identity',
        'PACKAGE': '@plateau/identity-web',
        'PORT': '20002',
        'IDENTITY_BACKEND_ORIGIN': 'http://identity-service:20000',
    },
    only=[
        'pnpm-lock.yaml',
        'pnpm-workspace.yaml',
        'api/gen',
        'web/packages',
        'app/identity/web',
    ],
)

docker_build(
    'plateau/admin-web',
    '.',
    dockerfile='deploy/docker/vben-web.Dockerfile',
    build_args={
        'APP': 'admin',
        'VBEN_APP_DIR': 'apps/web-antd',
        'VBEN_BUILD_SCRIPT': 'build',
    },
    only=[
        'pnpm-lock.yaml',
        'pnpm-workspace.yaml',
        'api/gen',
        'web/packages/plateau-utils',
        'app/admin/web',
        'deploy/docker/spa.nginx.conf',
    ],
)

docker_build(
    'plateau/console-web',
    '.',
    dockerfile='deploy/docker/vite-web.Dockerfile',
    build_args={
        'APP': 'console',
        'PACKAGE': '@plateau/console-web',
    },
    only=[
        'pnpm-lock.yaml',
        'pnpm-workspace.yaml',
        'api/gen',
        'web/packages',
        'app/console/web',
        'deploy/docker/spa.nginx.conf',
    ],
)

if enable_blog:
    docker_build(
        'plateau/blog-web',
        '.',
        dockerfile='deploy/docker/nuxt-web.Dockerfile',
        build_args={
            'APP': 'blog',
            'PACKAGE': '@plateau/blog-web',
            'PORT': '20992',
        },
        only=[
            'pnpm-lock.yaml',
            'pnpm-workspace.yaml',
            'api/gen',
            'web/packages',
            'app/blog/web',
        ],
    )

# ------------------------------------------------------------------------------
# 资源分组、依赖拓扑与本地运维端口转发
# ------------------------------------------------------------------------------
gateway_objects = [
    'plateau-envoy-proxy:envoyproxy',
    'plateau-envoy:gatewayclass',
    'plateau-gateway:gateway',
    'plateau-envoy-internal-proxy:envoyproxy',
    'plateau-envoy-internal:gatewayclass',
    'plateau-internal-gateway:gateway',
    'http-to-https-redirect:httproute',
    'id-route:httproute',
    'admin-mcp-route:httproute',
    'admin-app-route:httproute',
    'console-app-route:httproute',
    'cloud-api-route:httproute',
    'cloud-api-docs-route:httproute',
    's3-route:httproute',
    'admin-oidc-policy:securitypolicy',
    'console-oidc-policy:securitypolicy',
    'cloud-api-jwt-policy:securitypolicy',
    'plateau-gateway-traffic-policy:backendtrafficpolicy',
    'plateau-streaming-traffic-policy:backendtrafficpolicy',
    'plateau-wildcard-tls:certificate',
    'plateau-run-wildcard-tls:certificate',
    'config-network:configmap',
    'config-domain:configmap',
    'config-gateway:configmap',
    'config-autoscaler:configmap',
    'config-defaults:configmap',
    'config-gc:configmap',
    'config-observability:configmap',
]
if enable_blog:
    gateway_objects.append('blog-route:httproute')
if overlay == 'local':
    gateway_objects += [
        'plateau-selfsigned-issuer:issuer',
        'plateau-local-root-ca:certificate',
        'plateau-local-ca-issuer:issuer',
    ]

k8s_resource(
    new_name='envoy-gateway-routes',
    objects=gateway_objects,
    labels=['gateway'],
)

if overlay == 'local':
    infra_services = ['postgres', 'redis', 'kafka', 'clickhouse']
    if enable_blog:
        infra_services.append('meilisearch')
    for infra_svc in infra_services:
        k8s_resource(infra_svc, labels=['infra'])

    k8s_resource(
        'rustfs',
        port_forwards=['9001:9001'],
        links=['http://localhost:9001'],
        labels=['infra'],
    )
    k8s_resource(
        'openobserve',
        port_forwards=['5080:5080'],
        links=['http://localhost:5080'],
        labels=['infra'],
    )
    k8s_resource(
        'otel-collector',
        resource_deps=['openobserve'],
        labels=['infra'],
    )
    k8s_resource(
        'otel-application-logs',
        resource_deps=['clickhouse'],
        labels=['infra'],
    )
    k8s_resource(
        'mailpit',
        port_forwards=['8025:8025'],
        links=['http://localhost:8025'],
        labels=['infra'],
    )

    k8s_resource(
        'postgres-provision',
        resource_deps=['postgres'],
        labels=['init'],
    )
    k8s_resource(
        'openfga-migrate',
        resource_deps=['postgres-provision'],
        labels=['init'],
    )
    k8s_resource(
        'openfga',
        resource_deps=['openfga-migrate'],
        port_forwards=['18080:8080'],
        labels=['infra'],
    )
    k8s_resource(
        'kafka-provision',
        resource_deps=['kafka'],
        labels=['init'],
    )

openfga_deps = ['openfga'] if overlay == 'local' else []
k8s_resource(
    'openfga-setup',
    resource_deps=openfga_deps,
    labels=['init'],
)

identity_deps = ['identity-compile', 'openfga-setup'] + (['postgres-provision', 'redis', 'kafka-provision', 'mailpit'] if overlay == 'local' else [])
k8s_resource(
    'identity-service',
    resource_deps=identity_deps,
    links=['https://id.plateau.localhost/docs/'],
    labels=['backend'],
)

audit_deps = ['audit-compile', 'openfga-setup', 'identity-service'] + (['clickhouse', 'kafka-provision'] if overlay == 'local' else [])
k8s_resource(
    'audit-service',
    resource_deps=audit_deps,
    labels=['backend'],
)

rm_deps = ['resourcemanager-compile', 'openfga-setup', 'identity-service'] + (['postgres-provision', 'kafka-provision'] if overlay == 'local' else [])
k8s_resource(
    'resourcemanager-service',
    resource_deps=rm_deps,
    links=['https://api.plateau.localhost/docs/resourcemanager/'],
    labels=['backend'],
)

cloudrun_deps = ['cloudrun-compile', 'openfga-setup', 'identity-service'] + (['postgres-provision', 'kafka-provision', 'otel-application-logs'] if overlay == 'local' else [])
k8s_resource(
    'cloudrun-service',
    resource_deps=cloudrun_deps,
    links=['https://api.plateau.localhost/docs/cloudrun/'],
    labels=['backend'],
)

admin_deps = ['admin-compile', 'openfga-setup', 'identity-service', 'audit-service', 'resourcemanager-service'] + (['kafka-provision'] if overlay == 'local' else [])
k8s_resource(
    'admin-service',
    resource_deps=admin_deps,
    links=['https://admin.plateau.localhost/docs/'],
    labels=['backend'],
)

if enable_blog:
    blog_deps = ['blog-compile', 'openfga-setup', 'identity-service'] + (['postgres-provision', 'redis', 'meilisearch', 'rustfs', 'kafka-provision'] if overlay == 'local' else [])
    k8s_resource(
        'blog-service',
        resource_deps=blog_deps,
        links=['https://blog.plateau.localhost/docs/'],
        labels=['backend'],
    )

k8s_resource(
    'identity-web',
    resource_deps=['identity-service'],
    links=['https://id.plateau.localhost'],
    labels=['web'],
)
k8s_resource(
    'admin-web',
    resource_deps=['admin-service'],
    links=['https://admin.plateau.localhost'],
    labels=['web'],
)
k8s_resource(
    'console-web',
    resource_deps=['identity-service', 'resourcemanager-service', 'cloudrun-service'],
    links=['https://console.plateau.localhost'],
    labels=['web'],
)
if enable_blog:
    k8s_resource(
        'blog-web',
        resource_deps=['blog-service'],
        links=['https://blog.plateau.localhost'],
        labels=['web'],
    )
