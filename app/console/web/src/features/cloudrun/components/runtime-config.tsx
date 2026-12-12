import { LockKeyhole } from "lucide-react"
import type { Probe, RevisionTemplate } from "@plateau/api/plateau/cloudrun/v1"

function probeSummary(probe?: Probe) {
  if (!probe) return "未设置"
  const port = probe.httpGet?.port ?? probe.tcpSocket?.port ?? "容器端口"
  return probe.httpGet ? `HTTP GET ${probe.httpGet.path || "/"} · ${port}` : `TCP · ${port}`
}

export function RuntimeConfig({ template }: { template: RevisionTemplate }) {
  const { container, minInstanceCount, maxInstanceCount, maxInstanceRequestConcurrency, timeoutSeconds } = template
  const protocol = container?.protocol === "CONTAINER_PORT_PROTOCOL_H2C" ? "HTTP/2 (h2c)" : "HTTP/1"
  const fields = [
    ["CPU", container?.cpu],
    ["内存", container?.memory],
    ["容器端口", container?.containerPort && `${container.containerPort} · ${protocol}`],
    ["实例数", maxInstanceCount && `${minInstanceCount ?? 0} 至 ${maxInstanceCount}`],
    ["单实例最大并发", maxInstanceRequestConcurrency],
    ["请求超时", timeoutSeconds && `${timeoutSeconds} 秒`],
    ["启动探针", probeSummary(container?.startupProbe)],
    ["存活探针", probeSummary(container?.livenessProbe)],
  ] as const

  return (
    <div className="min-w-0 space-y-5 text-sm">
      <dl className="grid gap-x-6 gap-y-4 sm:grid-cols-2 lg:grid-cols-4">
        <div className="col-span-full">
          <dt className="text-[13px] text-muted-foreground">容器镜像</dt>
          <dd className="mt-1 font-mono break-all">{container?.image ?? "—"}</dd>
        </div>
        {fields.map(([label, value]) => (
          <div key={label}>
            <dt className="text-[13px] text-muted-foreground">{label}</dt>
            <dd className="mt-1 [overflow-wrap:anywhere]">{value ?? "—"}</dd>
          </div>
        ))}
        {(["command", "args"] as const).map((field) => container?.[field]?.length ? (
          <div key={field} className="col-span-full">
            <dt className="text-[13px] text-muted-foreground">{field === "command" ? "入口命令" : "参数"}</dt>
            <dd className="mt-1 font-mono break-all">{JSON.stringify(container[field])}</dd>
          </div>
        ) : null)}
      </dl>
      <div className="space-y-2">
        <h3 className="font-medium">变量和密钥</h3>
        {container?.env?.length ? (
          <dl className="divide-y divide-border">
            {container.env.map((entry) => (
              <div key={entry.name} className="grid gap-1 py-2 sm:grid-cols-[minmax(8rem,1fr)_2fr] sm:gap-4">
                <dt className="font-mono break-all">{entry.name}</dt>
                <dd className="break-all">
                  {entry.hasSecret ? (
                    <span className="inline-flex items-center gap-1 text-muted-foreground"><LockKeyhole className="size-3.5" />已托管</span>
                  ) : <code className="whitespace-pre-wrap">{entry.value || '""'}</code>}
                </dd>
              </div>
            ))}
          </dl>
        ) : <p className="text-muted-foreground">未设置环境变量</p>}
      </div>
    </div>
  )
}
